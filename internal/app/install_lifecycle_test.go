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
		if rc != 0 || !strings.Contains(out, "compress (PostToolUse, all tools)") {
			t.Fatalf("rc=%d out=%s err=%s", rc, out, errb)
		}
	}
	b, _ := os.ReadFile(sp)
	if strings.Count(string(b), "ctx-optimize hook post-tool") != 1 || strings.Count(string(b), "ctx-optimize hook session-start") != 1 || !strings.Contains(string(b), `"theme": "dark"`) {
		t.Fatalf("idempotent merge failed:\n%s", b)
	}
	if strings.Count(string(b), "ctx-optimize hook pre-tool") != 1 || !strings.Contains(string(b), `"matcher": "Read|read"`) {
		t.Fatalf("image hook must be installed once on Read:\n%s", b)
	}
	if rc, _, errb := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatalf("uninstall rc=%d %s", rc, errb)
	}
	b, _ = os.ReadFile(sp)
	if strings.Contains(string(b), "ctx-optimize") || !strings.Contains(string(b), `"theme": "dark"`) {
		t.Fatalf("uninstall must remove ours and keep the rest:\n%s", b)
	}
}

func TestInstallCompressWiresDevinExecHook(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("HOME", t.TempDir())
	cp := filepath.Join(xdg, "devin", "config.json")
	os.MkdirAll(filepath.Dir(cp), 0o755)
	os.WriteFile(cp, []byte(`{"theme_mode":"dark","hooks":{"PostToolUse":[{"hooks":[{"type":"command","command":"mine"}]}]}}`), 0o600)
	for i := 0; i < 2; i++ {
		lines := installLifecycle("devin", true, false)
		if len(lines) != 2 || !strings.Contains(lines[0], "compress (PostToolUse, all tools)") || !strings.Contains(lines[1], "image shrink") || strings.Contains(lines[1], "skipped") || strings.Contains(lines[0], "skipped") {
			t.Fatalf("devin compress hook not installed: %v", lines)
		}
	}
	b, _ := os.ReadFile(cp)
	s := string(b)
	if strings.Count(s, "ctx-optimize hook post-tool") != 1 || !strings.Contains(s, `"matcher": "*"`) || !strings.Contains(s, `"mine"`) || !strings.Contains(s, `"theme_mode": "dark"`) {
		t.Fatalf("idempotent merge into devin config failed:\n%s", s)
	}
	if st, _ := os.Stat(cp); st.Mode().Perm() != 0o600 {
		t.Fatal("mode must be kept")
	}
	if rc, _, errb := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatalf("uninstall rc=%d %s", rc, errb)
	}
	b, _ = os.ReadFile(cp)
	if strings.Contains(string(b), "ctx-optimize") || !strings.Contains(string(b), `"mine"`) {
		t.Fatalf("uninstall must remove ours and keep the rest:\n%s", b)
	}
	os.WriteFile(cp, []byte("{not json"), 0o600)
	if lines := installLifecycle("devin", true, false); !strings.Contains(lines[0], "skipped") {
		t.Fatalf("an unparsable devin config must not be touched: %v", lines)
	}
	if b, _ := os.ReadFile(cp); string(b) != "{not json" {
		t.Fatal("unparsable config was rewritten")
	}
}

func TestInstallLifecycleUnsupportedHosts(t *testing.T) {
	if got := installLifecycle("codex", true, false); !strings.Contains(got[0], "not supported") {
		t.Fatalf("unsupported hosts get an explicit no: %v", got)
	}
}
