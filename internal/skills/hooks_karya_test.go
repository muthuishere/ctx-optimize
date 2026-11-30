package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const karyaUserFile = `{
  "provider": {"mine": {"kind": "exec", "command": ["node", "p.js"]}},
  "model": "mine/fast",
  "hooks": {
    "PostToolUse": [{"matcher": "bash", "hooks": [{"type": "command", "command": "user-audit.sh"}]}],
    "Stop": [{"hooks": [{"type": "command", "command": "user-stop.sh"}]}]
  }
}
`

func karyaFile(t *testing.T) string {
	t.Helper()
	p, err := KaryaConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestKaryaInstallMergesKeepsEverythingElseAndIsIdempotent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := karyaFile(t)
	if err := os.WriteFile(p, []byte(karyaUserFile), 0o600); err != nil {
		t.Fatal(err)
	}
	install := func() (bool, error) {
		_, c1, err := InstallKaryaPostTool()
		if err != nil {
			return false, err
		}
		_, c2, err := InstallKaryaPreToolImage()
		return c1 || c2, err
	}
	if changed, err := install(); err != nil || !changed {
		t.Fatalf("first install: changed=%v err=%v", changed, err)
	}
	first, _ := os.ReadFile(p)
	if changed, err := install(); err != nil || changed {
		t.Fatalf("second install must be a no-op: changed=%v err=%v", changed, err)
	}
	if again, _ := os.ReadFile(p); string(again) != string(first) {
		t.Fatal("a no-op install rewrote the file")
	}
	var root map[string]any
	if err := json.Unmarshal(first, &root); err != nil {
		t.Fatal(err)
	}
	if root["model"] != "mine/fast" || root["provider"] == nil {
		t.Fatalf("other keys lost: %s", first)
	}
	s := string(first)
	if !strings.Contains(s, "user-audit.sh") || !strings.Contains(s, "user-stop.sh") {
		t.Fatalf("the user's own hooks must survive:\n%s", s)
	}
	if strings.Count(s, "ctx-optimize hook") != 2 || !strings.Contains(s, KaryaPostToolCommand) || !strings.Contains(s, KaryaPreToolCommand) {
		t.Fatalf("want one PostToolUse and one PreToolUse entry of ours, flagged for karya:\n%s", s)
	}
	if !strings.Contains(s, `"matcher": "read"`) {
		t.Fatalf("the image entry belongs on Karya's read tool:\n%s", s)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode must be kept, got %v", st.Mode().Perm())
	}
}

func TestKaryaInstallCreatesTheFileAndUninstallRemovesOnlyOurs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := karyaFile(t)
	if _, changed, err := InstallKaryaPostTool(); err != nil || !changed {
		t.Fatalf("fresh install: changed=%v err=%v", changed, err)
	}
	if _, changed, err := InstallKaryaPreToolImage(); err != nil || !changed {
		t.Fatalf("image install: changed=%v err=%v", changed, err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `"matcher": "*"`) || !strings.Contains(string(b), KaryaPostToolCommand) {
		t.Fatalf("catch-all entry missing:\n%s", b)
	}
	// user hooks added after our install survive a clean uninstall
	var root map[string]any
	_ = json.Unmarshal(b, &root)
	hooks := root["hooks"].(map[string]any)
	hooks["PostToolUse"] = append(hooks["PostToolUse"].([]any), map[string]any{"matcher": "bash", "hooks": []any{map[string]any{"type": "command", "command": "mine.sh"}}})
	root["model"] = "keep"
	out, _ := json.Marshal(root)
	if err := os.WriteFile(p, out, 0o644); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveHooks()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range removed {
		found = found || r == p
	}
	if !found {
		t.Fatalf("RemoveHooks must report karya.json, got %v", removed)
	}
	b, _ = os.ReadFile(p)
	if strings.Contains(string(b), "ctx-optimize hook") || !strings.Contains(string(b), "mine.sh") || !strings.Contains(string(b), "keep") {
		t.Fatalf("uninstall must remove only our entry:\n%s", b)
	}
	// uninstalling again changes nothing
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
}

func TestKaryaInstallRefusesAFileItCannotParse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := karyaFile(t)
	if err := os.WriteFile(p, []byte("{ not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := InstallKaryaPostTool(); err == nil || changed {
		t.Fatalf("a malformed karya.json must be left alone (changed=%v err=%v)", changed, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "{ not json" {
		t.Fatal("the file was touched")
	}
}

func TestKaryaFoundByPathOrConfigDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if KaryaFound() {
		t.Fatal("neither karya on PATH nor ~/.karya: not found")
	}
	karyaFile(t) // creates ~/.karya
	if !KaryaFound() {
		t.Fatal("an existing ~/.karya must count")
	}
	os.RemoveAll(filepath.Dir(karyaFile(t)))
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "karya"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if !KaryaFound() {
		t.Fatal("karya on PATH must count")
	}
}

func TestHookPlatformsKaryaOnlyUnderAll(t *testing.T) {
	for choice, want := range map[string]bool{"": true, "ALL": true, "both": true, "CLAUDE": false, "AGENTS": false, "NONE": false} {
		m, err := HookPlatforms(choice)
		if err != nil {
			t.Fatal(err)
		}
		if m["karya"] != want {
			t.Fatalf("hooks=%q: karya allowed=%v, want %v", choice, m["karya"], want)
		}
	}
}
