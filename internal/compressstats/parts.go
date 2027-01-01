package compressstats

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Old rows live in parts beside the live file (ADR 2027-01-01-smaller-files):
// compress-<time>.ndjson, later gzipped as compress-<time>-<n>.ndjson.gz. A
// part's mtime is the time of its newest row, and that is what ages it out.
var partMax = int64(8 << 20) // the live file is rotated past this; also the size of a gzipped chunk

const partQuiet = time.Minute // a just-renamed part may still take an append

// parts lists the part files, oldest first. While a plain part still exists,
// the chunks made from it are left out: they hold the same rows.
func parts(root string) []string {
	all, _ := filepath.Glob(filepath.Join(root, "compress-*.ndjson*"))
	plain := map[string]bool{}
	for _, p := range all {
		if s, ok := strings.CutSuffix(p, ".ndjson"); ok {
			plain[s] = true
		}
	}
	var out []string
	for _, p := range all {
		if s, ok := strings.CutSuffix(p, ".ndjson.gz"); ok {
			if i := strings.LastIndexByte(s, '-'); i > 0 && plain[s[:i]] {
				continue
			}
		} else if !strings.HasSuffix(p, ".ndjson") {
			continue
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// readEvents reads every row: the parts, then the live file.
func readEvents(root string) ([]Event, error) {
	var evs []Event
	var err error
	for try := 0; try < 3; try++ { // a part can be gzipped between the listing and the open
		evs = evs[:0]
		for _, p := range append(parts(root), Path(root)) {
			if err = scanFile(p, func(line []byte) {
				var e Event
				if json.Unmarshal(line, &e) == nil {
					evs = append(evs, e)
				}
			}); errors.Is(err, fs.ErrNotExist) && p == Path(root) {
				err = nil
			}
			if err != nil {
				break
			}
		}
		if !errors.Is(err, fs.ErrNotExist) {
			break
		}
	}
	return evs, err
}

func scanFile(path string, fn func([]byte)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		zr, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		r = zr
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		fn(sc.Bytes())
	}
	return sc.Err()
}

// dropOldParts removes parts whose newest row is past keepDays.
func dropOldParts(root string, cutoff time.Time) {
	for _, p := range parts(root) {
		if st, err := os.Stat(p); err == nil && st.ModTime().Before(cutoff) {
			_ = os.Remove(p)
		}
	}
}

// rotate turns a large live file into a part. A rename loses no row.
func rotate(root string) bool {
	st, err := os.Stat(Path(root))
	if err != nil || st.Size() <= partMax {
		return false
	}
	return os.Rename(Path(root), filepath.Join(root, fmt.Sprintf("compress-%d.ndjson", time.Now().UnixNano()))) == nil
}

// Compact gzips the plain parts. It never runs inside a hook.
func Compact(root string) {
	for _, p := range parts(root) {
		st, err := os.Stat(p)
		if err != nil || !strings.HasSuffix(p, ".ndjson") || time.Since(st.ModTime()) < partQuiet {
			continue
		}
		gzipPart(p, st.ModTime())
	}
}

// gzipPart splits a plain part into gzipped chunks and removes it. The first
// rotation of an old log can be hundreds of MB; chunks let it age out in steps.
// On any failure the plain part stays and is tried again.
func gzipPart(path string, mtime time.Time) {
	stem := strings.TrimSuffix(path, ".ndjson")
	var buf bytes.Buffer
	var newest time.Time
	n, ok := 0, true
	flush := func() {
		if buf.Len() == 0 || !ok {
			return
		}
		if newest.IsZero() {
			newest = mtime
		}
		ok = writeGzip(fmt.Sprintf("%s-%04d.ndjson.gz", stem, n), buf.Bytes(), newest)
		buf.Reset()
		newest = time.Time{}
		n++
	}
	err := scanFile(path, func(line []byte) {
		var e Event
		if json.Unmarshal(line, &e) == nil && e.TS.After(newest) {
			newest = e.TS
		}
		buf.Write(line)
		buf.WriteByte('\n')
		if int64(buf.Len()) >= partMax {
			flush()
		}
	})
	if err != nil {
		return
	}
	flush()
	if ok {
		_ = os.Remove(path)
	}
}

func writeGzip(path string, data []byte, mtime time.Time) bool {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".compress-*.tmp")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	zw := gzip.NewWriter(tmp)
	_, err = zw.Write(data)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	return err == nil && os.Chtimes(tmp.Name(), mtime, mtime) == nil && os.Rename(tmp.Name(), path) == nil
}
