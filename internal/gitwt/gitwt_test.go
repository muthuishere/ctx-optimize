package gitwt

import (
	"os"
	"path/filepath"
	"testing"
)

func mk(t *testing.T, p string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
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

// linked builds the on-disk shape git leaves for a linked worktree, by hand
// (no git exec: detection must work without one).
func linked(t *testing.T, common, top, id string, relative bool) {
	t.Helper()
	gd := filepath.Join(common, "worktrees", id)
	mk(t, filepath.Join(gd, "commondir"), "../..\n")
	mk(t, filepath.Join(gd, "HEAD"), "ref: refs/heads/x\n")
	ptr := gd
	if relative {
		ptr, _ = filepath.Rel(top, gd)
	}
	mk(t, filepath.Join(top, ".git"), "gitdir: "+ptr+"\n")
}

func TestFindLinkedWorktree(t *testing.T) {
	root := real(t, t.TempDir())
	main := filepath.Join(root, "proj")
	if err := os.MkdirAll(filepath.Join(main, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []bool{false, true} {
		top := filepath.Join(root, "wt-abs")
		if rel {
			top = filepath.Join(root, "wt-rel")
		}
		linked(t, filepath.Join(main, ".git"), top, filepath.Base(top), rel)
		in := Find(top)
		if !in.Linked || in.ID != filepath.Base(top) || in.Top != top || in.MainRoot != main || in.RootName != "proj" {
			t.Fatalf("relative=%v: %+v", rel, in)
		}
		// a subdirectory resolves to the same checkout
		sub := filepath.Join(top, "pkg", "deep")
		os.MkdirAll(sub, 0o755)
		if got := Find(sub); got != in {
			t.Fatalf("subdir: %+v vs %+v", got, in)
		}
		if !IsLinkedTop(top) || IsLinkedTop(sub) {
			t.Fatalf("IsLinkedTop wrong for %s / %s", top, sub)
		}
	}
}

func TestFindMainCheckoutIsNotLinked(t *testing.T) {
	main := filepath.Join(real(t, t.TempDir()), "proj")
	os.MkdirAll(filepath.Join(main, ".git", "worktrees", "other"), 0o755)
	os.MkdirAll(filepath.Join(main, "sub"), 0o755)
	for _, d := range []string{main, filepath.Join(main, "sub")} {
		if in := Find(d); in.Linked {
			t.Fatalf("%s is a main checkout, got %+v", d, in)
		}
	}
	if IsLinkedTop(main) {
		t.Fatal("main checkout reported as a linked top")
	}
}

func TestFindSubmoduleIsNotLinked(t *testing.T) {
	root := real(t, t.TempDir())
	parent := filepath.Join(root, "parent")
	sub := filepath.Join(parent, "vendor", "lib")
	gd := filepath.Join(parent, ".git", "modules", "lib") // no commondir: a submodule
	mk(t, filepath.Join(gd, "HEAD"), "ref: refs/heads/main\n")
	mk(t, filepath.Join(sub, ".git"), "gitdir: ../../.git/modules/lib\n")
	if in := Find(sub); in.Linked {
		t.Fatalf("a submodule must keep a plain key, got %+v", in)
	}
	if IsLinkedTop(sub) {
		t.Fatal("submodule reported as a linked worktree top")
	}
	// ... but it is a nested checkout for the walks.
	if !IsNestedCheckout(sub) {
		t.Fatal("a submodule directory must count as a nested checkout")
	}
}

func TestFindBareRepositoryWithWorktrees(t *testing.T) {
	root := real(t, t.TempDir())
	for _, c := range []struct{ bare, want string }{
		{"repo.git", "repo"},
		{".bare", "proj"}, // the conventional hidden container borrows its parent's name
	} {
		container := filepath.Join(root, "proj-"+c.want+c.bare)
		if c.bare == ".bare" {
			container = filepath.Join(root, "proj")
		}
		common := filepath.Join(container, c.bare)
		os.MkdirAll(filepath.Join(common, "objects"), 0o755)
		top := filepath.Join(root, "wt-"+c.want)
		linked(t, common, top, "wt-"+c.want, false)
		in := Find(top)
		if !in.Linked || in.MainRoot != "" || in.RootName != c.want {
			t.Fatalf("%s: %+v", c.bare, in)
		}
	}
}

func TestFindNonGitAndBrokenPointers(t *testing.T) {
	root := real(t, t.TempDir())
	plain := filepath.Join(root, "plain", "a", "b")
	os.MkdirAll(plain, 0o755)
	if in := Find(plain); in.Linked {
		t.Fatalf("non-git directory: %+v", in)
	}
	// A .git file pointing at a directory that is gone (the main repo was moved
	// or the worktree pruned): not a worktree we can name. It must not panic or
	// error: the caller falls back to the plain key it would have used before.
	dangling := filepath.Join(root, "dangling")
	mk(t, filepath.Join(dangling, ".git"), "gitdir: "+filepath.Join(root, "gone", ".git", "worktrees", "x")+"\n")
	if in := Find(dangling); in.Linked {
		t.Fatalf("dangling gitdir: %+v", in)
	}
	for name, body := range map[string]string{"garbage": "not a pointer\n", "empty": "", "nodir": "gitdir:\n"} {
		d := filepath.Join(root, name)
		mk(t, filepath.Join(d, ".git"), body)
		if in := Find(d); in.Linked {
			t.Fatalf("%s .git file: %+v", name, in)
		}
	}
	// gitdir exists but commondir is blank
	gd := filepath.Join(root, "m", ".git", "worktrees", "w")
	mk(t, filepath.Join(gd, "commondir"), "  \n")
	mk(t, filepath.Join(root, "w", ".git"), "gitdir: "+gd+"\n")
	if in := Find(filepath.Join(root, "w")); in.Linked {
		t.Fatalf("blank commondir: %+v", in)
	}
}

func TestIsNestedCheckout(t *testing.T) {
	root := real(t, t.TempDir())
	mk(t, filepath.Join(root, "a", ".git"), "gitdir: x\n")
	os.MkdirAll(filepath.Join(root, "b", ".git"), 0o755)
	os.MkdirAll(filepath.Join(root, "c"), 0o755)
	for d, want := range map[string]bool{"a": true, "b": true, "c": false} {
		if got := IsNestedCheckout(filepath.Join(root, d)); got != want {
			t.Fatalf("%s: got %v want %v", d, got, want)
		}
	}
}
