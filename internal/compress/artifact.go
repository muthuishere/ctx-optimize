package compress

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Dir is the artifact directory under a store root.
func Dir(storeRoot string) string { return filepath.Join(storeRoot, "artifacts") }

// PathFor is where Save would put text: content-addressed, so it is known before
// anything is written (a preview can be sized and rejected without touching disk).
func PathFor(storeRoot, text string) string {
	sum := sha256.Sum256([]byte(text))
	return filepath.Join(Dir(storeRoot), hex.EncodeToString(sum[:])[:16]+".txt")
}

// Save writes text byte-for-byte as a content-addressed artifact (the same
// output always lands in the same file) with owner-only permissions, and
// removes artifacts older than keepDays. It returns the absolute path.
func Save(storeRoot, text string, keepDays int) (string, error) {
	dir := Dir(storeRoot)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := PathFor(storeRoot, text)
	if existing, err := os.ReadFile(path); err != nil || string(existing) != text {
		tmp, err := os.CreateTemp(dir, ".tmp-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp.Name())
		if err := tmp.Chmod(0o600); err != nil {
			tmp.Close()
			return "", err
		}
		if _, err := tmp.WriteString(text); err != nil {
			tmp.Close()
			return "", err
		}
		if err := tmp.Close(); err != nil {
			return "", err
		}
		if err := os.Rename(tmp.Name(), path); err != nil {
			return "", err
		}
	} else {
		now := time.Now()
		_ = os.Chtimes(path, now, now) // reuse keeps it alive
	}
	prune(dir, keepDays)
	return path, nil
}

// prune removes artifacts untouched for more than keepDays. Errors are
// ignored: cleanup must never fail a tool result.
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
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// Open reads an artifact. Only files inside the artifact directory are
// readable: read-lines is a recovery verb, not a general file reader.
func Open(storeRoot, path string) (string, error) {
	dir, err := filepath.Abs(Dir(storeRoot))
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path) // a bare artifact name is accepted
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("artifact not found: %s", path)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("artifact not found: %s", path)
	}
	if filepath.Dir(real) != realDir {
		return "", fmt.Errorf("read-lines only reads ctx-optimize artifacts under %s", dir)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
