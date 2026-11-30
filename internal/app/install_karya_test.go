package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeKaryaOnPath(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "karya"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin)
}

func karyaJSON(home string) string { return filepath.Join(home, ".karya", "karya.json") }

func TestInstallKaryaCompressAndUninstall(t *testing.T) {
	home := hostEnv(t)
	kp := karyaJSON(home)
	os.MkdirAll(filepath.Dir(kp), 0o755)
	os.WriteFile(kp, []byte(`{"model":"x/y","hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`), 0o644)
	var first string
	for i := 0; i < 2; i++ {
		rc, out, errb := runWithStdin(t, "", "install", "--karya", "--compress")
		if rc != 0 || !strings.Contains(out, "compress (PostToolUse, all tools)") || !strings.Contains(out, "image shrink (PreToolUse, read)") {
			t.Fatalf("rc=%d out=%s err=%s", rc, out, errb)
		}
		if i == 0 {
			first = readFileStr(kp)
		} else if readFileStr(kp) != first || !strings.Contains(out, "already installed") {
			t.Fatalf("second install must be a no-op:\n%s", out)
		}
	}
	s := readFileStr(kp)
	if !strings.Contains(s, "ctx-optimize hook post-tool --host karya") || !strings.Contains(s, "ctx-optimize hook pre-tool --host karya") || !strings.Contains(s, "mine.sh") || !strings.Contains(s, "x/y") {
		t.Fatalf("merge lost something:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "ctx-optimize", "SKILL.md")); err != nil {
		t.Fatalf("karya reads ~/.agents/skills: the skill must land there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("--karya must not write Claude's settings")
	}
	if rc, out, errb := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatalf("uninstall rc=%d %s %s", rc, out, errb)
	}
	s = readFileStr(kp)
	if strings.Contains(s, "ctx-optimize hook") || !strings.Contains(s, "mine.sh") || !strings.Contains(s, "x/y") {
		t.Fatalf("uninstall must remove only our entry:\n%s", s)
	}
}

func TestInstallKaryaWithoutCompressWritesNoHookFile(t *testing.T) {
	home := hostEnv(t)
	rc, out, errb := runWithStdin(t, "", "install", "--karya")
	if rc != 0 || !strings.Contains(out, "host      skill") {
		t.Fatalf("rc=%d %s %s", rc, out, errb)
	}
	if _, err := os.Stat(karyaJSON(home)); err == nil {
		t.Fatal("hooks are opt-in: a plain install must not create karya.json")
	}
}

func TestConfigOnInstallsKaryaWhenFoundOnPath(t *testing.T) {
	home := hostEnv(t)
	fakeKaryaOnPath(t)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(strings.ToLower(out), "karya") {
		t.Fatalf("karya on PATH must be found:\n%s", out)
	}
	if !strings.Contains(readFileStr(karyaJSON(home)), "hook post-tool --host karya") {
		t.Fatalf("hook missing:\n%s", out)
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "on"); !strings.Contains(o, "already installed") {
		t.Fatalf("second run must be idempotent:\n%s", o)
	}
}

func TestConfigOnInstallsKaryaWhenOnlyTheConfigDirExists(t *testing.T) {
	home := hostEnv(t)
	os.MkdirAll(filepath.Join(home, ".karya"), 0o755)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(strings.ToLower(out), "karya") || !strings.Contains(readFileStr(karyaJSON(home)), "hook post-tool --host karya") {
		t.Fatalf("an existing ~/.karya must be found:\n%s", out)
	}
}

func TestConfigOnSkipsKaryaWhenNotFound(t *testing.T) {
	home := hostEnv(t)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(strings.ToLower(out), "karya") || strings.Count(out, "host not found") != 2 {
		t.Fatalf("an absent third host must be silent (only claude and devin report):\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".karya")); err == nil {
		t.Fatal("a missing host must not be created")
	}
}

func TestConfigOnHooksSettingGatesKarya(t *testing.T) {
	for choice, want := range map[string]bool{"ALL": true, "CLAUDE": false, "AGENTS": false, "NONE": false} {
		home := hostEnv(t)
		fakeKaryaOnPath(t)
		runCLI(t, 0, "config", "hooks", choice)
		out, _ := runCLI(t, 0, "config", "input-compress", "on")
		got := strings.Contains(readFileStr(karyaJSON(home)), "hook post-tool --host karya")
		if got != want {
			t.Fatalf("hooks=%s: karya hook installed=%v, want %v\n%s", choice, got, want, out)
		}
		if !want && choice != "NONE" && !strings.Contains(out, "host     hooks skipped (config hooks = "+choice+")") {
			t.Fatalf("hooks=%s: must say why karya was skipped:\n%s", choice, out)
		}
	}
}

func TestOffLeavesKaryaHookInPlaceAsPassThrough(t *testing.T) {
	home := hostEnv(t)
	fakeKaryaOnPath(t)
	runCLI(t, 0, "config", "input-compress", "on")
	out, _ := runCLI(t, 0, "config", "input-compress", "off")
	if !strings.Contains(out, "pass through") || !strings.Contains(readFileStr(karyaJSON(home)), "hook post-tool --host karya") {
		t.Fatalf("off must leave the entry (pass-through):\n%s", out)
	}
}
