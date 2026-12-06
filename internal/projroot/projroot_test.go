package projroot

import (
	"os"
	"path/filepath"
	"testing"
)

func mk(t *testing.T, p string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func real(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFindFromNestedDirs(t *testing.T) {
	repo := t.TempDir()
	mk(t, filepath.Join(repo, ".ctxoptimize", "config.json"), "{}")
	deep := filepath.Join(repo, "a", "b", "c")
	os.MkdirAll(deep, 0o755)
	got, ok := Find(deep)
	if !ok || real(t, got) != real(t, repo) {
		t.Fatalf("Find(%s) = %q %v", deep, got, ok)
	}
	if _, ok := Find(t.TempDir()); ok {
		t.Fatal("no config anywhere must not be found")
	}
}

// A linked worktree nested INSIDE its main checkout must never inherit the main
// checkout's config: the worktree top is a boundary (it holds its own checkout).
func TestFindStopsAtANestedLinkedWorktree(t *testing.T) {
	main := t.TempDir()
	mk(t, filepath.Join(main, ".ctxoptimize", "config.json"), `{"input_compression":"on"}`)
	gitdir := filepath.Join(main, ".git")
	wtGit := filepath.Join(gitdir, "worktrees", "wt1")
	mk(t, filepath.Join(wtGit, "commondir"), "../..\n")
	wt := filepath.Join(main, "nested", "wt1")
	mk(t, filepath.Join(wt, ".git"), "gitdir: "+wtGit+"\n")
	sub := filepath.Join(wt, "pkg", "x")
	os.MkdirAll(sub, 0o755)

	if got, ok := Find(sub); ok {
		t.Fatalf("a worktree without its own config inherited the parent's: %q", got)
	}
	// With its own committed config, the worktree's wins.
	mk(t, filepath.Join(wt, ".ctxoptimize", "config.json"), "{}")
	got, ok := Find(sub)
	if !ok || real(t, got) != real(t, wt) {
		t.Fatalf("worktree config not found: %q %v", got, ok)
	}
}

func TestWriteRoot(t *testing.T) {
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	deep := filepath.Join(repo, "sub", "deep")
	os.MkdirAll(deep, 0o755)
	// No config yet: the git checkout top, not the cwd (the audit saw repo/sub/deep/.ctxoptimize).
	if got := WriteRoot(deep); real(t, got) != real(t, repo) {
		t.Fatalf("WriteRoot(%s) = %q, want the repo top %q", deep, got, repo)
	}
	// An existing config wins over the git top (a module's own config).
	mk(t, filepath.Join(repo, "sub", ".ctxoptimize", "config.json"), "{}")
	if got := WriteRoot(deep); real(t, got) != real(t, filepath.Join(repo, "sub")) {
		t.Fatalf("existing config must win: %q", got)
	}
	// Not in a repo at all: start itself.
	plain := t.TempDir()
	if got := WriteRoot(plain); real(t, got) != real(t, plain) {
		t.Fatalf("no repo: %q", got)
	}
}
