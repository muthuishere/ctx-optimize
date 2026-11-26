package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallDefaultsDoNotIncludeLifecycleHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	rc, out, errb := runWithStdin(t, "", "install", "--claude")
	if rc != 0 {
		t.Fatalf("rc=%d %s", rc, errb)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if strings.Contains(string(b), "hook post-tool") || strings.Contains(string(b), "hook session-start") {
		t.Fatalf("lifecycle hooks are opt-in; default install wrote them:\n%s", b)
	}
	if strings.Contains(out, "compress") {
		t.Fatalf("default output must not mention lifecycle hooks:\n%s", out)
	}
}

func TestInstallOptInLifecycleAndUninstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	sp := filepath.Join(home, ".claude", "settings.json")
	os.MkdirAll(filepath.Dir(sp), 0o755)
	os.WriteFile(sp, []byte(`{"theme":"dark"}`), 0o644)
	for i := 0; i < 2; i++ {
		rc, out, errb := runWithStdin(t, "", "install", "--claude", "--compress", "--session-check")
		if rc != 0 || !strings.Contains(out, "compress (PostToolUse, Bash)") {
			t.Fatalf("rc=%d out=%s err=%s", rc, out, errb)
		}
	}
	b, _ := os.ReadFile(sp)
	if strings.Count(string(b), "ctx-optimize hook post-tool") != 1 || strings.Count(string(b), "ctx-optimize hook session-start") != 1 || !strings.Contains(string(b), `"theme": "dark"`) {
		t.Fatalf("idempotent merge failed:\n%s", b)
	}
	if rc, _, errb := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatalf("uninstall rc=%d %s", rc, errb)
	}
	b, _ = os.ReadFile(sp)
	if strings.Contains(string(b), "ctx-optimize") || !strings.Contains(string(b), `"theme": "dark"`) {
		t.Fatalf("uninstall must remove ours and keep the rest:\n%s", b)
	}
}

func TestInstallCompressRefusesDevinWithReason(t *testing.T) {
	lines := installLifecycle("devin", true, false)
	if len(lines) != 1 || !strings.Contains(lines[0], "ignores result replacement") {
		t.Fatalf("devin must be told why nothing was installed: %v", lines)
	}
	if got := installLifecycle("codex", true, false); !strings.Contains(got[0], "not supported") {
		t.Fatalf("unsupported hosts get an explicit no: %v", got)
	}
}
