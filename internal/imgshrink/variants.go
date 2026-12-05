package imgshrink

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Source is one PNG or JPEG read once, so the card (ADR 56) can make its whole
// menu of copies from a single decode.
type Source struct {
	W, H   int
	Bytes  int
	SHA    string // first 16 hex of the content sha256
	format string // png | jpeg
	data   []byte
	img    image.Image
}

// Open reads src for the variant makers. The same limits as Shrink apply
// (type, size, pixel count); any failure is an error the caller turns into a
// fall back.
func Open(src string) (*Source, error) {
	if !IsImagePath(src) {
		return nil, fmt.Errorf("not a PNG or JPEG: %s", filepath.Base(src))
	}
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("unreadable")
	}
	if info.Size() > maxFileBytes {
		return nil, fmt.Errorf("too large")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("unreadable")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, fmt.Errorf("corrupt")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, fmt.Errorf("too large")
	}
	sum := sha256.Sum256(data)
	return &Source{W: cfg.Width, H: cfg.Height, Bytes: len(data), SHA: hex.EncodeToString(sum[:])[:16], format: format, data: data}, nil
}

func (s *Source) ext() string {
	if s.format == "jpeg" {
		return ".jpg"
	}
	return ".png"
}

// Scaled writes (or reuses) a copy of exactly w x h, grayscale when gray, as
// <sha>-<tag>.png|jpg under Dir(storeRoot), and returns its path. Same exact
// integer box filter as Shrink, so the bytes are the same on every platform.
func (s *Source) Scaled(storeRoot string, w, h int, gray bool, tag string, keepDays int) (string, error) {
	out := filepath.Join(Dir(storeRoot), s.SHA+"-"+tag+s.ext())
	if reuse(out) {
		return out, nil
	}
	if s.img == nil {
		img, _, err := image.Decode(bytes.NewReader(s.data))
		if err != nil {
			return "", fmt.Errorf("corrupt")
		}
		s.img = img
	}
	scaled := resize(s.img, w, h)
	if gray {
		g := image.NewGray(scaled.Bounds())
		b := scaled.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				g.Set(x, y, color.GrayModel.Convert(scaled.At(x, y)))
			}
		}
		scaled = g
	}
	enc, err := encode(scaled, s.format)
	if err != nil {
		return "", err
	}
	return out, writeAtomic(storeRoot, out, enc, keepDays)
}

// Full writes (or reuses) a plain COPY of the original as <sha>-full.png|jpg.
// Always a copy, never a hard link: a link shares the user's inode, so touching
// its mtime on reuse would change the user's file, and the age-based prune
// would judge the copy by the user's old mtime and remove it before it is read.
func (s *Source) Full(storeRoot string, keepDays int) (string, error) {
	out := filepath.Join(Dir(storeRoot), s.SHA+"-full"+s.ext())
	if reuse(out) {
		return out, nil
	}
	return out, writeAtomic(storeRoot, out, s.data, keepDays)
}

// reuse refreshes the mtime of an existing non-empty copy (it is ours) and says so.
func reuse(p string) bool {
	if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		now := time.Now()
		_ = os.Chtimes(p, now, now)
		return true
	}
	return false
}

func writeAtomic(storeRoot, out string, data []byte, keepDays int) error {
	dir := Dir(storeRoot)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o600)
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		return fmt.Errorf("write failed")
	}
	if err := os.Rename(tmp.Name(), out); err != nil {
		return err
	}
	prune(dir, keepDays)
	return nil
}

// WriteFile stores data as name under Dir(storeRoot) the same way (atomic,
// mode 0600, pruned by age): the card files use it.
func WriteFile(storeRoot, name string, data []byte, keepDays int) (string, error) {
	out := filepath.Join(Dir(storeRoot), name)
	return out, writeAtomic(storeRoot, out, data, keepDays)
}

// Touch refreshes the mtime of one of our own files so the age prune keeps it.
func Touch(p string) { reuse(p) }

// Inside reports whether p is a file under Dir(storeRoot) (symlinks resolved on
// both sides, case-insensitive on Windows and macOS volumes): the pass-through
// rule that keeps a variant read from being turned into a card again.
func Inside(storeRoot, p string) bool {
	dir, err := filepath.EvalSymlinks(Dir(storeRoot))
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" { // case-insensitive volumes
		dir, real = strings.ToLower(dir), strings.ToLower(real)
	}
	rel, err := filepath.Rel(dir, real)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !hasDotDotPrefix(rel) && !filepath.IsAbs(rel)
}

func hasDotDotPrefix(rel string) bool {
	return len(rel) >= 3 && rel[:2] == ".." && (rel[2] == '/' || rel[2] == filepath.Separator)
}
