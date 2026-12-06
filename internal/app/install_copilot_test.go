package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeCopilotOnPath(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "copilot"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin)
}

func copilotHooksDirOf(home string) string { return filepath.Join(home, ".copilot", "hooks") }

func TestInstallCopilotCompressAndUninstall(t *testing.T) {
	home := hostEnv(t)
	dir := copilotHooksDirOf(home)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "mine.json"), []byte(`{"version":1,"hooks":{"sessionEnd":[{"type":"command","bash":"echo bye"}]}}`), 0o644)
	cf := filepath.Join(dir, "ctx-optimize-compress.json")
	var first string
	for i := 0; i < 2; i++ {
		rc, out, errb := runWithStdin(t, "", "install", "--copilot", "--compress")
		if rc != 0 || !strings.Contains(out, "compress + image shrink (postToolUse, preToolUse view)") {
			t.Fatalf("rc=%d out=%s err=%s", rc, out, errb)
		}
		if i == 0 {
			first = readFileStr(cf)
		} else if readFileStr(cf) != first || !strings.Contains(out, "already installed") {
			t.Fatalf("second install must be a no-op:\n%s", out)
		}
	}
	s := readFileStr(cf)
	if !strings.Contains(s, "ctx-optimize hook post-tool --host copilot") || !strings.Contains(s, "ctx-optimize hook pre-tool --host copilot") {
		t.Fatalf("compress hook file wrong:\n%s", s)
	}
	if !strings.Contains(readFileStr(filepath.Join(dir, "ctx-optimize.json")), "hook-context --format copilot") {
		t.Fatal("the sessionStart pointer must still be installed beside it")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("--copilot must not write Claude's settings")
	}
	if rc, out, errb := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatalf("uninstall rc=%d %s %s", rc, out, errb)
	}
	for _, f := range []string{"ctx-optimize-compress.json", "ctx-optimize.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("uninstall left %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "mine.json")); err != nil {
		t.Fatal("uninstall must keep the user's own hook file")
	}
}

func TestInstallCopilotWithoutCompressWritesOnlyThePointer(t *testing.T) {
	home := hostEnv(t)
	rc, out, errb := runWithStdin(t, "", "install", "--copilot")
	if rc != 0 {
		t.Fatalf("rc=%d %s %s", rc, out, errb)
	}
	if _, err := os.Stat(filepath.Join(copilotHooksDirOf(home), "ctx-optimize-compress.json")); err == nil {
		t.Fatal("compression hooks are opt-in: a plain install must not write them")
	}
}

func TestConfigOnInstallsCopilotWhenFoundOnPath(t *testing.T) {
	home := hostEnv(t)
	fakeCopilotOnPath(t)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if !strings.Contains(out, "copilot") {
		t.Fatalf("config input-compress on must report the Copilot hook file:\n%s", out)
	}
	if !strings.Contains(readFileStr(filepath.Join(copilotHooksDirOf(home), "ctx-optimize-compress.json")), "--host copilot") {
		t.Fatal("hook file not written")
	}
}

func TestConfigOnWritesNoCopilotFilesWhenCopilotIsAbsent(t *testing.T) {
	home := hostEnv(t)
	t.Setenv("PATH", t.TempDir())
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(strings.ToLower(out), "copilot") {
		t.Fatalf("an absent Copilot stays silent:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".copilot")); err == nil {
		t.Fatal("an absent Copilot must not get a config directory")
	}
}
