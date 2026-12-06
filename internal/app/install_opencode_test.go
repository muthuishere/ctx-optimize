package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/skills"
)

func openCodePluginFile(home string) string {
	return filepath.Join(home, ".config", "opencode", "plugins", "ctx-optimize.js")
}

func TestInstallOpenCodeCompressAndUninstall(t *testing.T) {
	home := hostEnv(t)
	pp := openCodePluginFile(home)
	os.MkdirAll(filepath.Dir(pp), 0o755)
	mine := filepath.Join(filepath.Dir(pp), "mine.js")
	os.WriteFile(mine, []byte("// user plugin\n"), 0o644)
	var first string
	for i := 0; i < 2; i++ {
		rc, out, errb := runWithStdin(t, "", "install", "--opencode", "--compress")
		if rc != 0 || !strings.Contains(out, "compress + image (plugin, execute.after, all tools)") {
			t.Fatalf("rc=%d out=%s err=%s", rc, out, errb)
		}
		if i == 0 {
			first = readFileStr(pp)
		} else if readFileStr(pp) != first || !strings.Contains(out, "already installed") {
			t.Fatalf("second install must be a no-op:\n%s", out)
		}
	}
	if !strings.Contains(first, "ctx-optimize:managed:opencode-plugin") || !strings.Contains(first, "--host") {
		t.Fatalf("plugin content wrong:\n%s", first)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "ctx-optimize", "SKILL.md")); err != nil {
		t.Fatalf("opencode reads ~/.claude/skills: the skill must land there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("--opencode must not write Claude's settings")
	}
	if rc, out, errb := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatalf("uninstall rc=%d %s %s", rc, out, errb)
	}
	if _, err := os.Stat(pp); !os.IsNotExist(err) {
		t.Fatal("uninstall must remove our plugin")
	}
	if readFileStr(mine) != "// user plugin\n" {
		t.Fatal("uninstall touched a user plugin")
	}
}

func TestInstallOpenCodeWithoutCompressWritesNoPlugin(t *testing.T) {
	home := hostEnv(t)
	rc, out, errb := runWithStdin(t, "", "install", "--opencode")
	if rc != 0 || !strings.Contains(out, "opencode  skill") || !strings.Contains(out, "reads AGENTS.md") {
		t.Fatalf("rc=%d %s %s", rc, out, errb)
	}
	if _, err := os.Stat(openCodePluginFile(home)); err == nil {
		t.Fatal("hooks are opt-in: a plain install must not write the plugin")
	}
}

func TestInstallOpenCodeRefusesAUserPluginOfTheSameName(t *testing.T) {
	home := hostEnv(t)
	pp := openCodePluginFile(home)
	os.MkdirAll(filepath.Dir(pp), 0o755)
	os.WriteFile(pp, []byte("export default {id:'mine'}\n"), 0o644)
	rc, out, _ := runWithStdin(t, "", "install", "--opencode", "--compress")
	if rc != 0 || !strings.Contains(out, "skipped") || readFileStr(pp) != "export default {id:'mine'}\n" {
		t.Fatalf("a user's file must be left alone and reported:\nrc=%d %s", rc, out)
	}
}

func TestConfigOnInstallsOpenCodeWhenItsConfigDirExists(t *testing.T) {
	home := hostEnv(t)
	os.MkdirAll(filepath.Join(home, ".config", "opencode"), 0o755)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if !strings.Contains(readFileStr(openCodePluginFile(home)), "ctx-optimize:managed:opencode-plugin") {
		t.Fatalf("plugin missing:\n%s", out)
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "on"); !strings.Contains(o, "already installed") {
		t.Fatalf("second run must be idempotent:\n%s", o)
	}
	o, _ := runCLI(t, 0, "config", "input-compress", "off")
	if _, err := os.Stat(openCodePluginFile(home)); err != nil || !strings.Contains(o, "pass through") {
		t.Fatalf("off leaves the plugin in place as a pass-through:\n%s", o)
	}
}

func TestConfigOnSkipsOpenCodeWhenNotFoundAndHonoursHooksSetting(t *testing.T) {
	home := hostEnv(t)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(strings.ToLower(out), "opencode") {
		t.Fatalf("an absent host must be silent:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "opencode")); err == nil {
		t.Fatal("a missing host must not be created")
	}
	for choice, want := range map[string]bool{"ALL": true, "CLAUDE": false, "AGENTS": false, "NONE": false} {
		home := hostEnv(t)
		os.MkdirAll(filepath.Join(home, ".config", "opencode"), 0o755)
		runCLI(t, 0, "config", "hooks", choice)
		out, _ := runCLI(t, 0, "config", "input-compress", "on")
		_, err := os.Stat(openCodePluginFile(home))
		if (err == nil) != want {
			t.Fatalf("hooks=%s: plugin installed=%v, want %v\n%s", choice, err == nil, want, out)
		}
		if !want && choice != "NONE" && !strings.Contains(out, "opencode hooks skipped (config hooks = "+choice+")") {
			t.Fatalf("hooks=%s: must say why it was skipped:\n%s", choice, out)
		}
	}
}

func TestInstallOpenCodeRefusesAV1Runtime(t *testing.T) {
	home := hostEnv(t)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\necho 1.17.5\n"), 0o755)
	t.Setenv("PATH", bin)
	t.Cleanup(skills.SetOpenCodeProbeTimeout(30 * time.Second)) // the verdict must not depend on process start speed under load
	rc, out, _ := runWithStdin(t, "", "install", "--opencode", "--compress")
	if rc != 0 || !strings.Contains(out, "1.x runtime") || !strings.Contains(out, "not installed") {
		t.Fatalf("must say why, clearly:\nrc=%d %s", rc, out)
	}
	if _, err := os.Stat(openCodePluginFile(home)); err == nil {
		t.Fatal("no plugin may be written for a 1.x runtime")
	}
}
