package compress

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Saved outputs older than plainFor are kept as <name>.gz (ADR 2027-01-01-smaller-files).
// Until then the printed path opens with cat, rg or Read; after that read-lines does.
const (
	gzSuffix = ".gz"
	plainFor = 72 * time.Hour // of 738 real direct opens, 8 came after 24h, 2 after 72h, none after 7 days
	oneBlock = 4096           // a file this small takes one disk block either way
)

// Compact gzips the saved outputs that are old enough. It is the slow part of
// the job and never runs inside a hook.
func Compact(storeRoot string) {
	dir := Dir(storeRoot)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := e.Name()
		if !isArtifactName(n) || strings.HasSuffix(n, gzSuffix) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= oneBlock || time.Since(info.ModTime()) < plainFor {
			continue
		}
		gzipFile(filepath.Join(dir, n), info.ModTime())
	}
}

// gzipFile replaces path with path.gz, keeping mtime. Any failure leaves the
// plain file as it was; so does a use of the file while it was being read.
func gzipFile(path string, mtime time.Time) {
	in, err := os.Open(path)
	if err != nil {
		return
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	zw := gzip.NewWriter(tmp)
	_, err = io.Copy(zw, in)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil || os.Chtimes(tmp.Name(), mtime, mtime) != nil || os.Rename(tmp.Name(), path+gzSuffix) != nil {
		return
	}
	if st, err := os.Stat(path); err == nil && st.ModTime().Equal(mtime) {
		_ = os.Remove(path)
	}
}

func readGzip(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(zr)
	return string(data), err
}
