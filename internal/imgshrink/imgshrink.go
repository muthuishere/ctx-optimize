// Package imgshrink makes a smaller copy of a large PNG or JPEG so the model
// pays for fewer image tokens (ADR 55). Standard library only, and
// deterministic: the resize is an exact integer box (area-average) filter, so
// the same input and edge give the same bytes on every platform.
package imgshrink

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultEdge is the default long-edge cap (compress.image_max_edge).
const DefaultEdge = 1024

const (
	maxFileBytes = 64 << 20
	maxPixels    = 40_000_000 // the working planes cost 8 bytes a pixel; this bounds a decompression bomb to ~0.3 GB
	jpegQuality  = 85
	// DefaultKeepDays mirrors the artifact retention of ADR 54 rule 7.
	DefaultKeepDays = 7
)

// Dir is where shrunk copies live under a store root.
func Dir(storeRoot string) string { return filepath.Join(storeRoot, "artifacts", "images") }

// EstTokens is the image token estimate of the Anthropic vision docs:
// ceil(w/28) x ceil(h/28). An estimate, not a tokenizer count.
func EstTokens(w, h int) int {
	if w <= 0 || h <= 0 {
		return 0
	}
	return ((w + 27) / 28) * ((h + 27) / 28)
}

// StatReason folds a Result into the four reasons the stats record.
func StatReason(r Result) string {
	switch {
	case r.Changed:
		return "shrunk"
	case r.Reason == "under-edge":
		return "small"
	case r.Reason == "unsupported":
		return "unsupported"
	}
	return "error"
}

// Usage is the shrunk-copy count and bytes under a store root; nothing is
// created when the folder is missing.
func Usage(storeRoot string) (files int, bytes int64) {
	entries, err := os.ReadDir(Dir(storeRoot))
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".tmp-") {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			files++
			bytes += info.Size()
		}
	}
	return files, bytes
}

// IsImagePath reports whether the extension is one we can shrink.
func IsImagePath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg":
		return true
	}
	return false
}

// Result describes one shrink. Path is the file the model should read: the
// original when nothing changed.
type Result struct {
	Path              string
	Changed           bool
	Reason            string // why unchanged: "under-edge", "unsupported", "unreadable", "corrupt", "too-large"
	FromW, FromH      int
	ToW, ToH          int
	BytesIn, BytesOut int
}

// Shrink returns a copy of src whose long edge is at most edge, stored
// content-addressed under Dir(storeRoot). The user's file is never touched.
// Every failure is a pass-through (Path == src), never an error: a hook must
// not break a read.
func Shrink(storeRoot, src string, edge, keepDays int) Result {
	if edge <= 0 {
		edge = DefaultEdge
	}
	res := Result{Path: src}
	if !IsImagePath(src) {
		res.Reason = "unsupported"
		return res
	}
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		res.Reason = "unreadable"
		return res
	}
	if info.Size() > maxFileBytes {
		res.Reason = "too-large"
		return res
	}
	data, err := os.ReadFile(src)
	if err != nil {
		res.Reason = "unreadable"
		return res
	}
	res.BytesIn = len(data)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		res.Reason = "corrupt"
		return res
	}
	res.FromW, res.FromH = cfg.Width, cfg.Height
	long := cfg.Width
	if cfg.Height > long {
		long = cfg.Height
	}
	if long <= edge {
		res.Reason = "under-edge"
		return res
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		res.Reason = "too-large"
		return res
	}
	sum := sha256.Sum256(data)
	ext := ".png"
	if format == "jpeg" {
		ext = ".jpg"
	}
	dir := Dir(storeRoot)
	out := filepath.Join(dir, fmt.Sprintf("%s-%d%s", hex.EncodeToString(sum[:])[:16], edge, ext))
	tw, th := target(cfg.Width, cfg.Height, edge)
	res.ToW, res.ToH = tw, th
	if st, err := os.Lstat(out); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		now := time.Now()
		_ = os.Chtimes(out, now, now)
		res.Path, res.Changed, res.BytesOut = out, true, int(st.Size())
		return res
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		res.Reason = "corrupt"
		return res
	}
	enc, err := encode(resize(img, tw, th), format)
	if err != nil {
		res.Reason = "corrupt"
		return res
	}
	// No size guard on purpose: image tokens follow the pixel dimensions, not the
	// file size, so a flat PNG that re-encodes larger is still cheaper for the model.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		res.Reason = "unreadable"
		return res
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		res.Reason = "unreadable"
		return res
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o600)
	_, werr := tmp.Write(enc)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), out) != nil {
		res.Reason = "unreadable"
		return res
	}
	prune(dir, keepDays)
	res.Path, res.Changed, res.BytesOut = out, true, len(enc)
	return res
}

func target(w, h, edge int) (int, int) {
	if w >= h {
		return edge, max1((h*edge + w/2) / w)
	}
	return max1((w*edge + h/2) / h), edge
}

func max1(v int) int {
	if v < 1 {
		return 1
	}
	return v
}

func encode(img image.Image, format string) ([]byte, error) {
	var b bytes.Buffer
	if format == "jpeg" {
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
			return nil, err
		}
	} else if err := png.Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// prune removes copies untouched for more than keepDays; errors are ignored.
func prune(dir string, keepDays int) {
	if keepDays <= 0 {
		keepDays = DefaultKeepDays
	}
	cutoff := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// px is a premultiplied 16-bit RGBA pixel plane, 4 uint16 per pixel.
type plane struct {
	w, h int
	pix  []uint16
}

func toPlane(img image.Image) (*plane, bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	p := &plane{w: w, h: h, pix: make([]uint16, w*h*4)}
	opaque := true
	set := func(i int, r, g, bl, a uint32) {
		p.pix[i], p.pix[i+1], p.pix[i+2], p.pix[i+3] = uint16(r), uint16(g), uint16(bl), uint16(a)
		if a != 0xffff {
			opaque = false
		}
	}
	switch s := img.(type) {
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			row := s.Pix[y*s.Stride : y*s.Stride+w*4]
			for x := 0; x < w; x++ {
				r, g, bl, a := uint32(row[x*4]), uint32(row[x*4+1]), uint32(row[x*4+2]), uint32(row[x*4+3])
				// premultiply exactly like image/color: v*0x101 * a*0x101 / 0xffff
				a16 := a * 0x101
				set((y*w+x)*4, r*0x101*a16/0xffff, g*0x101*a16/0xffff, bl*0x101*a16/0xffff, a16)
			}
		}
	case *image.RGBA:
		for y := 0; y < h; y++ {
			row := s.Pix[y*s.Stride : y*s.Stride+w*4]
			for x := 0; x < w; x++ {
				set((y*w+x)*4, uint32(row[x*4])*0x101, uint32(row[x*4+1])*0x101, uint32(row[x*4+2])*0x101, uint32(row[x*4+3])*0x101)
			}
		}
	default:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				set((y*w+x)*4, r, g, bl, a)
			}
		}
	}
	return p, opaque
}

// resize is an exact integer area average (separable box filter). Source pixel
// i covers [i*dw, (i+1)*dw) and destination pixel j covers [j*sw, (j+1)*sw) on
// a common integer axis, so the weights are exact overlaps and the sum is
// divided once, with round-half-up. No floating point, so no platform drift.
func resize(img image.Image, tw, th int) image.Image {
	src, opaque := toPlane(img)
	mid := &plane{w: tw, h: src.h, pix: make([]uint16, tw*src.h*4)}
	axis(src.w, tw, func(j int, lo, hi int, weights func(i int) uint64) {
		for y := 0; y < src.h; y++ {
			var acc [4]uint64
			for i := lo; i < hi; i++ {
				wt := weights(i)
				o := (y*src.w + i) * 4
				for c := 0; c < 4; c++ {
					acc[c] += wt * uint64(src.pix[o+c])
				}
			}
			o := (y*tw + j) * 4
			for c := 0; c < 4; c++ {
				mid.pix[o+c] = uint16((acc[c] + uint64(src.w)/2) / uint64(src.w))
			}
		}
	})
	dst := &plane{w: tw, h: th, pix: make([]uint16, tw*th*4)}
	axis(src.h, th, func(j int, lo, hi int, weights func(i int) uint64) {
		for x := 0; x < tw; x++ {
			var acc [4]uint64
			for i := lo; i < hi; i++ {
				wt := weights(i)
				o := (i*tw + x) * 4
				for c := 0; c < 4; c++ {
					acc[c] += wt * uint64(mid.pix[o+c])
				}
			}
			o := (j*tw + x) * 4
			for c := 0; c < 4; c++ {
				dst.pix[o+c] = uint16((acc[c] + uint64(src.h)/2) / uint64(src.h))
			}
		}
	})
	if opaque {
		out := image.NewRGBA(image.Rect(0, 0, tw, th))
		for i := 0; i < tw*th; i++ {
			out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = uint8(dst.pix[i*4]>>8), uint8(dst.pix[i*4+1]>>8), uint8(dst.pix[i*4+2]>>8), 255
		}
		return out
	}
	out := image.NewNRGBA(image.Rect(0, 0, tw, th))
	for i := 0; i < tw*th; i++ {
		c := color.NRGBA64Model.Convert(color.RGBA64{R: dst.pix[i*4], G: dst.pix[i*4+1], B: dst.pix[i*4+2], A: dst.pix[i*4+3]}).(color.NRGBA64)
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = uint8(c.R>>8), uint8(c.G>>8), uint8(c.B>>8), uint8(c.A>>8)
	}
	return out
}

// axis walks destination index j over [0, d) and hands the source range and
// the exact integer overlap weight of each source index.
func axis(s, d int, fn func(j, lo, hi int, weight func(i int) uint64)) {
	for j := 0; j < d; j++ {
		a, b := j*s, (j+1)*s // dest cell on the common axis
		lo, hi := a/d, (b+d-1)/d
		if hi > s {
			hi = s
		}
		jj, aa, bb := j, a, b
		fn(jj, lo, hi, func(i int) uint64 {
			l, r := i*d, (i+1)*d
			if l < aa {
				l = aa
			}
			if r > bb {
				r = bb
			}
			return uint64(r - l)
		})
	}
}
