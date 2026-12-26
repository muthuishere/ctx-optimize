package teamserver

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/blob"
)

// A pack is one tar.gz: src/ (the files of the commit) and graph/ (its stores
// without the index, which is rebuilt where it is unpacked).
const maxSource = 10 << 20 // a file above this is left out: no card shows it

func writePack(dst io.Writer, src, graph string) error {
	bw := bufio.NewWriterSize(dst, 1<<20)
	gz, _ := gzip.NewWriterLevel(bw, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	add := func(root, as string, skip func(rel string, d fs.DirEntry) bool) error {
		return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel != "." && skip(rel, d) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			fi, err := f.Stat()
			if err != nil {
				return err
			}
			if as == "src/" && fi.Size() > maxSource {
				return nil
			}
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: as + rel, Mode: 0o600, Size: fi.Size()}); err != nil {
				return err
			}
			_, err = io.CopyN(tw, f, fi.Size())
			return err
		})
	}
	err := add(src, "src/", func(rel string, d fs.DirEntry) bool {
		base := strings.ToLower(path.Base(rel))
		return base == ".git" || base == ".env" || strings.HasPrefix(base, ".env.")
	})
	if err == nil {
		err = add(graph, "graph/", func(rel string, d fs.DirEntry) bool {
			return strings.HasSuffix(rel, "graph/index") || strings.Contains(path.Base(rel), ".tmp-")
		})
	}
	return errors.Join(err, tw.Close(), gz.Close(), bw.Flush())
}

// fetchPack unpacks into a new folder dir. On any error dir is gone again.
func fetchPack(ctx context.Context, data blob.Store, key, dir string) (err error) {
	rc, _, err := data.Get(ctx, key)
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	root, err := os.OpenRoot(dir) // nothing in a pack can be written outside dir
	if err != nil {
		return err
	}
	defer root.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(rc, 1<<20))
	if err != nil {
		return errors.New("the pack is damaged")
	}
	tr := tar.NewReader(gz)
	made := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			// Read to the end, so that a cut-off or damaged pack is noticed.
			if _, err := io.Copy(io.Discard, gz); err != nil {
				return errors.New("the pack is damaged")
			}
			return nil
		}
		if err != nil || h.Typeflag != tar.TypeReg || !filepath.IsLocal(filepath.FromSlash(h.Name)) {
			return errors.New("the pack is damaged")
		}
		name := filepath.FromSlash(h.Name)
		if d := filepath.Dir(name); !made[d] {
			if err := root.MkdirAll(d, 0o700); err != nil {
				return err
			}
			made[d] = true
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err != nil || cerr != nil {
			return errors.New("the pack is damaged, or the disk is full")
		}
	}
}
