package skills

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A hooks.json we cannot use must be left byte for byte, with no saved copy.
func TestAgyLeavesUnusableFileAlone(t *testing.T) {
	for _, body := range []string{"null", "[1]", "// mine\n{}", "not json"} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
		p := agyHooksFile(t)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
		if _, _, err := InstallAgyCompress(); err == nil {
			t.Errorf("%q: install must refuse", body)
		}
		if _, err := RemoveHooks(); err != nil {
			t.Errorf("%q: uninstall must carry on past agy's file: %v", body, err)
		}
		if b, _ := os.ReadFile(p); string(b) != body {
			t.Errorf("%q: changed to %q", body, b)
		}
		if _, err := os.Stat(p + ".ctx-optimize-before"); err == nil {
			t.Errorf("%q: a saved copy was left behind", body)
		}
	}
}

func TestAgyLeavesAForeignOwnerKeyAlone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	p := agyHooksFile(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	mine := `{"ctx-optimize":{"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"my-own.sh"}]}]}}`
	_ = os.WriteFile(p, []byte(mine), 0o644)
	if _, changed, err := InstallAgyCompress(); changed || !errors.Is(err, ErrAgyForeignKey) {
		t.Fatalf("install: changed %v err %v", changed, err)
	}
	if _, ok, err := RemoveAgyHooks(); ok || err != nil {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if _, changed, err := SyncAgyImageHook(); changed || err != nil {
		t.Fatalf("sync: %v %v", changed, err)
	}
	if b, _ := os.ReadFile(p); string(b) != mine {
		t.Fatalf("changed: %s", b)
	}
}

// ~/.gemini alone is the Gemini CLI, not agy.
func TestAgyFoundNeedsItsOwnFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	_ = os.MkdirAll(filepath.Join(home, ".gemini"), 0o755)
	if AgyFound() {
		t.Fatal("a bare ~/.gemini is not agy")
	}
	_ = os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-cli"), 0o755)
	if !AgyFound() {
		t.Fatal("agy's own folder counts")
	}
}
