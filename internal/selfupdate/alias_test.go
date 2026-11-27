package selfupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureAliasUnix(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "ctx-optimize")
	os.WriteFile(exe, []byte("x"), 0o755)
	p, created, err := ensureAlias("linux", exe)
	if err != nil || !created || p != filepath.Join(dir, "ctxo") {
		t.Fatalf("got %q %v %v", p, created, err)
	}
	if tgt, _ := os.Readlink(p); tgt != "ctx-optimize" {
		t.Fatalf("relative target want ctx-optimize, got %q", tgt)
	}
	if _, created, err := ensureAlias("linux", exe); err != nil || created {
		t.Fatalf("second call must be a no-op: %v %v", created, err)
	}
}

func TestEnsureAliasLeavesForeignAlone(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "ctx-optimize")
	os.WriteFile(filepath.Join(dir, "ctxo"), []byte("theirs"), 0o755)
	if _, _, err := ensureAlias("darwin", exe); err == nil {
		t.Fatal("foreign ctxo must not be replaced")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "ctxo")); string(b) != "theirs" {
		t.Fatal("foreign ctxo was modified")
	}
	os.WriteFile(filepath.Join(dir, "ctxo.cmd"), []byte("theirs"), 0o644)
	if _, _, err := ensureAlias("windows", exe+".exe"); err == nil {
		t.Fatal("foreign ctxo.cmd must not be replaced")
	}
}

func TestEnsureAliasWindowsShim(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "ctx-optimize.exe")
	p, created, err := ensureAlias("windows", exe)
	if err != nil || !created || p != filepath.Join(dir, "ctxo.cmd") {
		t.Fatalf("got %q %v %v", p, created, err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "@\"%~dp0ctx-optimize.exe\" %*\r\n" {
		t.Fatalf("shim body %q", b)
	}
	if _, created, err := ensureAlias("windows", exe); err != nil || created {
		t.Fatalf("second call must be a no-op: %v %v", created, err)
	}
}

func TestEnsureAliasSymlinkCases(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "ctx-optimize")
	os.WriteFile(exe, []byte("x"), 0o755)
	p := filepath.Join(dir, "ctxo")
	os.Symlink(exe, p) // absolute target to us: ours
	if _, created, err := ensureAlias("linux", exe); err != nil || created {
		t.Fatalf("absolute link to exe is ours: %v %v", created, err)
	}
	os.Remove(p)
	os.Symlink(filepath.Join(dir, "gone"), p) // dangling, elsewhere: not ours
	if _, _, err := ensureAlias("linux", exe); err == nil {
		t.Fatal("dangling foreign link must be left alone")
	}
	if tgt, _ := os.Readlink(p); tgt != filepath.Join(dir, "gone") {
		t.Fatal("foreign link modified")
	}
}

func TestEnsureAliasUnwritableDir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores permissions")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "ctx-optimize")
	os.WriteFile(exe, []byte("x"), 0o755)
	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	_, _, err := ensureAlias("linux", exe)
	if err == nil {
		t.Fatal("want an error in a read-only dir")
	}
	if h := AliasHint(exe, err); !strings.Contains(h, "ln -s ctx-optimize") {
		t.Fatalf("hint %q", h)
	}
}
