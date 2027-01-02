// Package testpin keeps a test binary away from the developer's real machine.
// The Claude and Devin settings resolvers read HOME, XDG_CONFIG_HOME and
// CLAUDE_CONFIG_DIR; Karya resolves ~/.karya from HOME alone (it has no
// relocation variable; KARYA_SETTINGS only adds a flag-level file we never read); a test that inherits them from the shell writes the real
// settings files (2026-11-29 incident). A package's TestMain calls Pin before
// anything runs, and a guard test calls Inside on every resolved path.
package testpin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	// Root is the temp tree every pinned variable points into.
	Root string
	// RealHome is the developer's home as inherited, kept only to assert nothing resolves under it.
	RealHome string
)

// Pin points HOME, XDG_CONFIG_HOME, CTX_OPTIMIZE_STORE into a fresh temp tree and
// sets CLAUDE_CONFIG_DIR to the empty string (the resolver then falls back to
// HOME/.claude, inside the tree). It returns the cleanup to defer.
func Pin() func() {
	RealHome, _ = os.UserHomeDir()
	r, err := os.MkdirTemp("", "ctxo-testpin-")
	if err != nil {
		panic(err)
	}
	if rr, err := filepath.EvalSymlinks(r); err == nil {
		r = rr
	}
	Root = r
	os.Setenv("HOME", filepath.Join(r, "home"))
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(r, "xdg"))
	os.Setenv("CLAUDE_CONFIG_DIR", "")
	os.Setenv("CLAUDE_CODE_SESSION_ID", "") // recovery rows carry it; a test run inside Claude Code must not
	os.Setenv("KARYA_SETTINGS", "")
	os.Setenv("COPILOT_HOME", "")        // empty: the resolver falls back to HOME/.copilot, inside the tree
	os.Setenv("OPENCODE_CONFIG_DIR", "") // empty: the resolver falls back to XDG_CONFIG_HOME/opencode, inside the tree
	os.Setenv("CTX_OPTIMIZE_STORE", filepath.Join(r, "store"))
	// The size-limit cleaner also looks at the temp folder and the user cache
	// folder: both must be inside the tree.
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		os.Setenv(k, r)
	}
	os.Setenv("CTX_OPTIMIZE_CACHE_DIR", "")
	os.Setenv("XDG_CACHE_HOME", filepath.Join(r, "cache"))
	os.Setenv("LOCALAPPDATA", filepath.Join(r, "cache"))
	os.Setenv("USERPROFILE", filepath.Join(r, "home"))
	os.MkdirAll(filepath.Join(r, "home"), 0o755)
	return func() {
		// A test that runs "go" under the pinned HOME fills HOME/go/pkg/mod with
		// read-only files; RemoveAll cannot delete those (it leaked ~260 MB per
		// test binary), so make the tree writable first.
		filepath.WalkDir(r, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(p, 0o755)
			}
			return nil
		})
		os.RemoveAll(r)
	}
}

// resolve makes path absolute and follows symlinks through its longest existing ancestor.
func resolve(path string) string {
	p, _ := filepath.Abs(path)
	rest := ""
	for q := p; ; q = filepath.Dir(q) {
		if rq, err := filepath.EvalSymlinks(q); err == nil {
			return filepath.Join(rq, rest)
		}
		rest = filepath.Join(filepath.Base(q), rest)
		if filepath.Dir(q) == q {
			return p
		}
	}
}

// Inside fails the test when path is outside the temp tree of this test run
// (the pinned Root or the test's own t.TempDir) or under the real home.
func Inside(t *testing.T, label, path string) {
	t.Helper()
	if path == "" {
		t.Fatalf("%s resolved to an empty path", label)
	}
	p := resolve(path)
	// This run's own temp tree is fine wherever it is: on Windows the temp
	// folder lies under the user's home.
	if Root != "" && strings.HasPrefix(p, resolve(Root)+string(os.PathSeparator)) {
		return
	}
	tmp, _ := filepath.EvalSymlinks(os.TempDir())
	if RealHome != "" && (p == RealHome || strings.HasPrefix(p, RealHome+string(os.PathSeparator))) {
		t.Fatalf("%s resolves to %s, under the real home %s", label, p, RealHome)
	}
	if !strings.HasPrefix(p, tmp+string(os.PathSeparator)) {
		t.Fatalf("%s resolves to %s, outside the temp root %s", label, p, tmp)
	}
}
