package teamserver

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// A pack is one tar.gz: src/ (the files of a commit) and graph/ (its stores
// without the index, which is rebuilt where it is unpacked). A full pack has all
// of them. A delta has the files that differ from a full one, its base, and as
// first entry the list of files the base has and it has not.
const (
	maxSource = 10 << 20 // a file above this is left out: no card shows it
	goneEntry = "gone"
	maxGone   = 64 << 20
)

type packFile struct {
	name, path string // in the pack, on this disk
	size       int64
}

// listFiles is what a pack of these two folders holds.
func listFiles(src, graph string) (out []packFile, err error) {
	for _, r := range []struct{ root, as string }{{src, "src/"}, {graph, "graph/"}} {
		err := filepath.WalkDir(r.root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(r.root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			base := strings.ToLower(path.Base(rel))
			skip := !d.IsDir() && inIndex(rel) || strings.Contains(base, ".tmp-")
			if r.as == "src/" {
				skip = base == ".git" || base == ".env" || strings.HasPrefix(base, ".env.")
			}
			if rel != "." && skip {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			if r.as == "graph/" || fi.Size() <= maxSource {
				out = append(out, packFile{r.as + rel, p, fi.Size()})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// inIndex: name is a file of a store's lookup index, STORE/graph/index/FILE.
func inIndex(name string) bool {
	d := path.Dir(name)
	return path.Base(d) == "index" && path.Base(path.Dir(d)) == "graph"
}

// differ compares files with an unpacked base. bytes counts what is changed.
func differ(files []packFile, base string) (changed []packFile, gone []string, bytes int64, err error) {
	old, err := listFiles(filepath.Join(base, "src"), filepath.Join(base, "graph"))
	if err != nil {
		return nil, nil, 0, err
	}
	was := make(map[string]packFile, len(old))
	for _, f := range old {
		was[f.name] = f
	}
	other := make([]bool, len(files))
	errs := make([]error, 8)
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := range errs {
		wg.Go(func() {
			for errs[w] == nil {
				i := int(next.Add(1)) - 1
				if i >= len(files) {
					return
				}
				o, ok := was[files[i].name]
				if other[i] = !ok || o.size != files[i].size; !other[i] {
					other[i], errs[w] = contentDiffers(files[i].path, o.path)
				}
			}
		})
	}
	wg.Wait()
	for i, f := range files {
		delete(was, f.name)
		if other[i] {
			changed = append(changed, f)
			bytes += f.size
		}
	}
	for n := range was {
		gone = append(gone, n)
	}
	slices.Sort(gone)
	return changed, gone, bytes, errors.Join(errs...)
}

func contentDiffers(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	x, y := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, errA := io.ReadFull(fa, x)
		m, errB := io.ReadFull(fb, y)
		if !bytes.Equal(x[:n], y[:m]) {
			return true, nil
		}
		for _, err := range []error{errA, errB} {
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return false, err
			}
		}
		if errA != nil || errB != nil {
			return false, nil
		}
	}
}

func writePack(dst io.Writer, files []packFile, gone []string) error {
	bw := bufio.NewWriterSize(dst, 1<<20)
	gz, _ := gzip.NewWriterLevel(bw, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	put := func(name string, size int64, r io.Reader) error {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: size}); err != nil {
			return err
		}
		_, err := io.CopyN(tw, r, size)
		return err
	}
	var err error
	if len(gone) > 0 {
		list, _ := json.Marshal(gone)
		err = put(goneEntry, int64(len(list)), bytes.NewReader(list))
	}
	for _, p := range files {
		if err != nil {
			break
		}
		var f *os.File
		if f, err = os.Open(p.path); err == nil {
			err = put(p.name, p.size, f)
			f.Close()
		}
	}
	return errors.Join(err, tw.Close(), gz.Close(), bw.Flush())
}

// linkBase completes an unpacked delta with the files of its base. They are the
// same files on disk, not copies, so a branch costs only what it changes.
// Nothing may write to them: a graph file is always replaced, never edited, and
// what a lookup adds (metrics) is a file of its own.
func linkBase(dir, base string, has map[string]bool, gone []string) error {
	stale := map[string]bool{} // stores whose graph is not the base's: their index is not either
	for _, n := range gone {
		has[n] = true
	}
	for n := range has {
		if d := path.Dir(n); path.Base(d) == "graph" && strings.HasPrefix(n, "graph/") {
			stale[d+"/index"] = true
		}
	}
	made := map[string]bool{}
	return filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		// a store's lock file is never shared between two stores
		if has[name] || stale[path.Dir(name)] || inIndex(name) && path.Base(name) == store.LockFileName {
			return nil
		}
		to := filepath.Join(dir, rel)
		if d := filepath.Dir(to); !made[d] {
			if err := os.MkdirAll(d, 0o700); err != nil {
				return err
			}
			made[d] = true
		}
		if os.Link(p, to) == nil {
			return nil
		}
		return copyFile(p, to) // a disk without hard links
	})
}

func copyFile(from, to string) error {
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	fi, err := r.Stat()
	if err != nil {
		return err
	}
	w, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if err = errors.Join(err, w.Close()); err != nil {
		return err
	}
	return os.Chtimes(to, fi.ModTime(), fi.ModTime()) // the index knows its graph by this
}

// fetchPack unpacks into a new folder dir and says which files it wrote and
// which the base has too many. On any error dir is gone again.
func fetchPack(ctx context.Context, data blob.Store, key, dir string) (has map[string]bool, gone []string, err error) {
	damaged := errors.New("the pack is damaged")
	rc, _, err := data.Get(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	defer rc.Close()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	root, err := os.OpenRoot(dir) // nothing in a pack can be written outside dir
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(rc, 1<<20))
	if err != nil {
		return nil, nil, damaged
	}
	has = map[string]bool{}
	tr := tar.NewReader(gz)
	made := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			// Read to the end, so that a cut-off or damaged pack is noticed.
			if _, err := io.Copy(io.Discard, gz); err != nil {
				return nil, nil, damaged
			}
			return has, gone, nil
		}
		if err != nil || h.Typeflag != tar.TypeReg || !filepath.IsLocal(filepath.FromSlash(h.Name)) {
			return nil, nil, damaged
		}
		if h.Name == goneEntry {
			if h.Size > maxGone || json.NewDecoder(tr).Decode(&gone) != nil {
				return nil, nil, damaged
			}
			continue
		}
		has[path.Clean(h.Name)] = true
		name := filepath.FromSlash(h.Name)
		if d := filepath.Dir(name); !made[d] {
			if err := root.MkdirAll(d, 0o700); err != nil {
				return nil, nil, err
			}
			made[d] = true
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, nil, err
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err != nil || cerr != nil {
			return nil, nil, errors.New("the pack is damaged, or the disk is full")
		}
	}
}
