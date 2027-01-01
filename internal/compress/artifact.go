package compress

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Dir is the artifact directory under a store root.
func Dir(storeRoot string) string { return filepath.Join(storeRoot, "artifacts") }

// DefaultMaxStoreMB caps the whole artifact directory (ADR 54): the oldest
// files go first when a write would take it past this.
const DefaultMaxStoreMB = 1024

// prettySuffix names the pretty-printed sidecar of a one-line JSON artifact.
const prettySuffix = ".pretty.json"

// PathFor is where Save would put text: content-addressed, so it is known before
// anything is written (a preview can be sized and rejected without touching disk).
func PathFor(storeRoot, text string) string {
	sum := sha256.Sum256([]byte(text))
	return filepath.Join(Dir(storeRoot), hex.EncodeToString(sum[:])[:16]+".txt")
}

// PrettyPathFor is the sidecar next to PathFor(text).
func PrettyPathFor(storeRoot, text string) string {
	return strings.TrimSuffix(PathFor(storeRoot, text), ".txt") + prettySuffix
}

// Save writes text byte-for-byte as a content-addressed artifact (the same
// output always lands in the same file) with owner-only permissions, and
// removes artifacts older than keepDays. It returns the absolute path.
func Save(storeRoot, text string, keepDays int) (string, error) {
	return SaveSidecar(storeRoot, text, "", keepDays, 0)
}

// SaveSidecar is Save plus an optional pretty-printed sidecar (pretty != "")
// and the total-size cap maxMB (0 = DefaultMaxStoreMB). Pruning (age, then the
// cap, oldest first) never removes the files just written.
func SaveSidecar(storeRoot, text, pretty string, keepDays, maxMB int) (string, error) {
	dir := Dir(storeRoot)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := PathFor(storeRoot, text)
	if err := writeOnce(dir, path, text); err != nil {
		return "", err
	}
	protect := []string{filepath.Base(path)}
	if pretty != "" {
		pp := PrettyPathFor(storeRoot, text)
		if err := writeOnce(dir, pp, pretty); err != nil {
			return "", err
		}
		protect = append(protect, filepath.Base(pp))
	}
	prune(dir, keepDays, maxMB, protect)
	return path, nil
}

// writeOnce writes data to path atomically unless it already holds exactly it
// (then only the mtime moves, so a reused artifact stays alive).
func writeOnce(dir, path, data string) error {
	if existing, err := os.ReadFile(path); err == nil && string(existing) == data {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		return nil
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	_ = os.Remove(path + gzSuffix) // stored once: an older gzipped copy is now stale
	return nil
}

// artifactKey names the pair "<sha>.txt" + "<sha>.pretty.json" by "<sha>".
func artifactKey(n string) string {
	n = strings.TrimSuffix(n, gzSuffix)
	return strings.TrimSuffix(strings.TrimSuffix(n, prettySuffix), ".txt")
}

func isArtifactName(n string) bool {
	n = strings.TrimSuffix(n, gzSuffix)
	return strings.HasSuffix(n, ".txt") || strings.HasSuffix(n, prettySuffix)
}

// prune removes artifacts untouched for more than keepDays, then the oldest
// ones until the directory fits maxMB. Files named in protect stay. Errors are
// ignored: cleanup must never fail a tool result.
func prune(dir string, keepDays, maxMB int, protect []string) {
	imgDir := filepath.Join(dir, "images") // ADR 55 shrunk copies count against the same cap (rule 8)
	if keepDays <= 0 {
		keepDays = DefaultKeepDays
	}
	if maxMB <= 0 {
		maxMB = DefaultMaxStoreMB
	}
	cutoff := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type fe struct {
		name string
		size int64
		mod  time.Time
	}
	var live []fe
	var total int64
	for _, e := range entries {
		if e.IsDir() || !isArtifactName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
			continue
		}
		live = append(live, fe{e.Name(), info.Size(), info.ModTime()})
		total += info.Size()
	}
	if ies, err := os.ReadDir(imgDir); err == nil {
		for _, e := range ies {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".tmp-") {
				continue
			}
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			name := "images/" + e.Name()
			if info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, name))
				continue
			}
			live = append(live, fe{name, info.Size(), info.ModTime()})
			total += info.Size()
		}
	}
	limit := int64(maxMB) << 20
	if total <= limit {
		return
	}
	sort.Slice(live, func(i, j int) bool {
		if !live[i].mod.Equal(live[j].mod) {
			return live[i].mod.Before(live[j].mod)
		}
		return live[i].name < live[j].name
	})
	// An original and its pretty sidecar go together (a preview that names a
	// missing file is worse than none), oldest group first; a group touched in the
	// last minute may belong to a concurrent hook and stays.
	keep := map[string]bool{}
	for _, p := range protect {
		keep[artifactKey(p)] = true
	}
	type group struct {
		key   string
		files []fe
		newer time.Time
	}
	byKey := map[string]*group{}
	var groups []*group
	for _, f := range live {
		k := artifactKey(f.name)
		g := byKey[k]
		if g == nil {
			g = &group{key: k}
			byKey[k] = g
			groups = append(groups, g)
		}
		g.files = append(g.files, f)
		if f.mod.After(g.newer) {
			g.newer = f.mod
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if !groups[i].newer.Equal(groups[j].newer) {
			return groups[i].newer.Before(groups[j].newer)
		}
		return groups[i].key < groups[j].key
	})
	fresh := time.Now().Add(-time.Minute)
	for _, g := range groups {
		if total <= limit {
			break
		}
		if keep[g.key] || g.newer.After(fresh) {
			continue
		}
		for _, f := range g.files {
			if os.Remove(filepath.Join(dir, f.name)) == nil {
				total -= f.size
			}
		}
	}
}

// Enforce applies the age and size caps to the whole artifact directory,
// shrunk image copies included. protect names files that stay ("images/<file>"
// for a copy). Anything touched in the last minute stays too.
func Enforce(storeRoot string, keepDays, maxMB int, protect ...string) {
	prune(Dir(storeRoot), keepDays, maxMB, protect)
}

// Usage is the artifact directory's file count and total bytes (ctx-optimize
// status). A missing directory is zero, and nothing is created.
func Usage(storeRoot string) (files int, bytes int64) {
	entries, err := os.ReadDir(Dir(storeRoot))
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		if e.IsDir() || !isArtifactName(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			files++
			bytes += info.Size()
		}
	}
	return files, bytes
}

// Open reads an artifact. Only files inside the artifact directory are
// readable: read-lines is a recovery verb, not a general file reader.
func Open(storeRoot, path string) (string, error) {
	dir, err := filepath.Abs(Dir(storeRoot))
	if err != nil {
		return "", err
	}
	path = strings.TrimSuffix(path, gzSuffix) // either name of a saved output works
	notSaved := fmt.Errorf("%s is not a saved output: read-lines only reads the file named after \"Original:\" (under %s); read any other file with your read tool", path, dir)
	if !filepath.IsAbs(path) {
		if strings.ContainsAny(path, `/\`) {
			return "", notSaved
		}
		if !strings.HasSuffix(path, ".txt") && !strings.HasSuffix(path, prettySuffix) {
			return "", notSaved
		}
		path = filepath.Join(dir, path) // a bare artifact name is accepted
	}
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		real, err = filepath.EvalSymlinks(path + gzSuffix)
	}
	if err != nil {
		if filepath.Dir(filepath.Clean(path)) == dir {
			return "", fmt.Errorf("artifact not found: %s", path)
		}
		return "", notSaved
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("artifact not found: %s", path)
	}
	if filepath.Dir(real) != realDir {
		return "", notSaved
	}
	if strings.HasSuffix(real, gzSuffix) {
		return readGzip(real)
	}
	data, err := os.ReadFile(real)
	if errors.Is(err, os.ErrNotExist) {
		return readGzip(real + gzSuffix) // gzipped since we looked
	}
	if err != nil {
		return "", err
	}
	return string(data), nil
}
