package app

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeAgents puts stub programs on the test's PATH: they exit at once, so no
// real CLI is ever run.
func fakeAgents(t *testing.T, bin string, names ...string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("stub programs are shell scripts")
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

var everyAgent = []string{"claude", "devin", "opencode", "copilot", "agy"}

// fileState is every file under dir with its content and time.
func fileState(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != "audit.ndjson" {
			st, serr := d.Info()
			if serr == nil {
				out[p] = st.ModTime().String() + "\n" + slurp(p)
			}
		}
		return nil
	})
	return out
}

// age moves every file into the past, so any rewrite shows as a new time.
func age(dir string) {
	old := time.Now().Add(-time.Hour)
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			os.Chtimes(p, old, old)
		}
		return nil
	})
}

func sameFiles(t *testing.T, label string, a, b map[string]string) {
	t.Helper()
	for p, v := range a {
		if b[p] != v {
			t.Errorf("%s: %s changed or removed", label, p)
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			t.Errorf("%s: %s was created", label, p)
		}
	}
}

func results(t *testing.T, code int, args ...string) map[string]string {
	t.Helper()
	out, _ := runCLI(t, code, append(append([]string{"config", "output-delegate"}, args...), "--json")...)
	var rows []helperRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	m := map[string]string{}
	for _, r := range rows {
		m[r.Host] = r.Result
	}
	return m
}

func TestOutputDelegateTwiceOnAndOff(t *testing.T) {
	for _, host := range everyAgent {
		t.Run(host, func(t *testing.T) {
			home, bin := machineEnv(t)
			fakeAgents(t, bin, host)
			if got := results(t, 0, "on", "--"+host)[host]; got != "changed" {
				t.Fatalf("first on: %q", got)
			}
			age(home)
			before := fileState(t, filepath.Dir(home))
			if got := results(t, 0, "on", "--"+host)[host]; got != "already on" {
				t.Fatalf("second on: %q", got)
			}
			sameFiles(t, "second on", before, fileState(t, filepath.Dir(home)))
			if got := results(t, 0)[host]; got != "on" {
				t.Fatalf("status: %q", got)
			}
			if got := results(t, 0, "off", "--"+host)[host]; got != "changed" {
				t.Fatalf("first off: %q", got)
			}
			age(home)
			before = fileState(t, filepath.Dir(home))
			if got := results(t, 0, "off", "--"+host)[host]; got != "already off" {
				t.Fatalf("second off: %q", got)
			}
			sameFiles(t, "second off", before, fileState(t, filepath.Dir(home)))
			if got := results(t, 0)[host]; got != "off" {
				t.Fatalf("status after off: %q", got)
			}
		})
	}
}

// A missing or outdated file of ours is rewritten.
func TestOutputDelegateRepairsOurFiles(t *testing.T) {
	home, bin := machineEnv(t)
	fakeAgents(t, bin, "claude")
	runCLI(t, 0, "config", "output-delegate", "on", "--claude")
	scout := filepath.Join(home, ".claude", "agents", "ctx-scout.md")
	want := slurp(scout)
	for _, broken := range []string{"", want + "stale\n"} {
		if broken == "" {
			os.Remove(scout)
		} else {
			putFile(t, scout, broken)
		}
		if got := results(t, 0, "on", "--claude")["claude"]; got != "changed" || slurp(scout) != want {
			t.Fatalf("repair: %q", got)
		}
	}
}

func TestOutputDelegateAllActsOnlyOnInstalled(t *testing.T) {
	t.Run("none, and folders alone do not count", func(t *testing.T) {
		home, _ := machineEnv(t)
		// Folders, and files only ctx-optimize writes.
		for _, d := range []string{".claude/skills/ctx-optimize", ".copilot/hooks", ".config/opencode/plugins", ".gemini/config"} {
			if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		putFile(t, filepath.Join(home, ".claude", "settings.json"), "{}\n")
		putFile(t, filepath.Join(home, ".config", "devin", "config.json"),
			`{"agent":{"subagent_model":"x"},"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"ctx-optimize hook routing-pointer --host devin"}]}]}}`)
		before := fileState(t, filepath.Dir(home))
		out, _ := runCLI(t, 0, "config", "output-delegate", "on")
		if strings.Count(out, "not installed") != len(everyAgent) || !strings.Contains(out, "nothing to change") {
			t.Fatalf("%s", out)
		}
		sameFiles(t, "none installed", before, fileState(t, filepath.Dir(home)))
	})
	t.Run("some, by a file the agent wrote", func(t *testing.T) {
		home, _ := machineEnv(t)
		putFile(t, filepath.Join(home, ".claude.json"), "{}")
		putFile(t, filepath.Join(home, ".config", "devin", "config.json"), `{"version":1}`)
		got := results(t, 0, "on", "--all")
		for h, want := range map[string]string{"claude": "changed", "devin": "changed", "opencode": "not installed", "copilot": "not installed", "agy": "not installed"} {
			if got[h] != want {
				t.Errorf("%s: %q, want %q", h, got[h], want)
			}
		}
	})
	t.Run("all", func(t *testing.T) {
		_, bin := machineEnv(t)
		fakeAgents(t, bin, everyAgent...)
		for _, args := range [][]string{{"on"}, {"off"}} {
			got := results(t, 0, args...)
			for _, h := range everyAgent {
				if got[h] != "changed" {
					t.Errorf("%s %s: %q", args[0], h, got[h])
				}
			}
		}
	})
}

func TestOutputDelegateOneFailureDoesNotStopOthers(t *testing.T) {
	home, bin := machineEnv(t)
	fakeAgents(t, bin, "claude", "copilot")
	mine := filepath.Join(home, ".claude", "agents", "ctx-scout.md")
	putFile(t, mine, "---\nname: ctx-scout\n---\nmine\n")
	out, errOut := runCLI(t, 1, "config", "output-delegate", "on")
	if !strings.Contains(out, "claude    failed: refusing to overwrite") || !strings.Contains(out, "copilot   changed") || !strings.Contains(out, "restart: ") {
		t.Fatalf("%s\n%s", out, errOut)
	}
	if slurp(mine) != "---\nname: ctx-scout\n---\nmine\n" {
		t.Fatal("user's ctx-scout was overwritten")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("a failed host still wrote settings.json")
	}
}

func TestOutputDelegateNamedButMissingAndRefusals(t *testing.T) {
	home, bin := machineEnv(t)
	fakeAgents(t, bin, "claude")
	before := fileState(t, filepath.Dir(home))
	for args, want := range map[string]string{
		"on --codex":           "not supported on Codex",
		"on --project":         "--project is not supported",
		"maybe --claude":       "use on or off",
		"on off":               "usage:",
		"off --claude --codex": "not supported on Codex",
	} {
		_, errOut := runCLI(t, 1, append([]string{"config", "output-delegate"}, strings.Fields(args)...)...)
		if !strings.Contains(errOut, want) {
			t.Errorf("%q: %q, want %q", args, errOut, want)
		}
	}
	if _, errOut := runCLI(t, 2, "config", "output-delegate", "on", "--nosuch"); !strings.Contains(errOut, "unknown flag --nosuch") {
		t.Errorf("--nosuch: %q", errOut)
	}
	sameFiles(t, "refusals", before, fileState(t, filepath.Dir(home)))
	out, _ := runCLI(t, 1, "config", "output-delegate", "on", "--devin")
	if !strings.Contains(out, "not installed on this machine, nothing written") {
		t.Fatal(out)
	}
	sameFiles(t, "missing host", before, fileState(t, filepath.Dir(home)))
	// A helper flag on another key is refused, not ignored.
	if _, errOut := runCLI(t, 1, "config", "hooks", "NONE", "--dry-run"); !strings.Contains(errOut, "output-delegate") {
		t.Fatal(errOut)
	}
}

func TestOutputDelegateDryRunAndFlagBeforeWord(t *testing.T) {
	home, bin := machineEnv(t)
	fakeAgents(t, bin, everyAgent...)
	before := fileState(t, filepath.Dir(home))
	out, _ := runCLI(t, 0, "config", "output-delegate", "on", "--dry-run")
	if strings.Count(out, "would change") != len(everyAgent) || !strings.Contains(out, "create") {
		t.Fatal(out)
	}
	runCLI(t, 0, "config", "output-delegate")
	sameFiles(t, "dry run and status", before, fileState(t, filepath.Dir(home)))
	// "--claude on": the flag parser takes the word as the flag's value.
	if got := results(t, 0, "--claude", "on"); got["claude"] != "changed" || len(got) != 1 {
		t.Fatal(got)
	}
}

func TestOutputDelegateOffAfterProgramRemoved(t *testing.T) {
	_, bin := machineEnv(t)
	for _, h := range everyAgent {
		fakeAgents(t, bin, h)
	}
	runCLI(t, 0, "config", "output-delegate", "on")
	for _, h := range everyAgent {
		os.Remove(filepath.Join(bin, h))
	}
	if got := results(t, 0)["copilot"]; got != "on (program not found)" {
		t.Fatalf("status: %q", got)
	}
	got := results(t, 0, "off")
	for _, h := range everyAgent {
		if got[h] != "changed" {
			t.Errorf("off %s: %q", h, got[h])
		}
	}
}

// A 0.22.0 record has no config_dir. It still undoes the folder it was made for,
// and never removes a value from a folder without our marks.
func TestClaudeUndoRecordFrom022(t *testing.T) {
	const userB = `{"env":{"CLAUDE_CODE_SUBAGENT_MODEL":"opus"}}`
	// old makes folders a and b, switches helpers on where asked, then rewrites
	// the state as 0.22.0 left it: one record, the default name, no config_dir.
	old := func(t *testing.T, onInB bool) (a, b string) {
		home, _ := machineEnv(t)
		a, b = filepath.Join(home, "a"), filepath.Join(home, "b")
		putFile(t, filepath.Join(a, "settings.json"), "{}\n")
		putFile(t, filepath.Join(b, "settings.json"), userB)
		if onInB {
			putFile(t, filepath.Join(b, "settings.json"), "{}\n")
		}
		t.Setenv("CLAUDE_CONFIG_DIR", a)
		runCLI(t, 0, "delegate", "claude", "on")
		if onInB {
			t.Setenv("CLAUDE_CONFIG_DIR", b)
			runCLI(t, 0, "delegate", "claude", "on")
		}
		state := filepath.Join(home, "ctxoptimize")
		names, err := filepath.Glob(filepath.Join(state, "delegate-host-claude-*.json"))
		if err != nil || len(names) == 0 {
			t.Fatalf("records: %v %v", names, err)
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(`{"host":"claude","managed_env":{"CLAUDE_CODE_SUBAGENT_EFFORT":{"existed":false},"CLAUDE_CODE_SUBAGENT_MODEL":{"existed":false}},"managed_agents":["ctx-scout"],"hook_installed":true}`), &rec); err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			os.Remove(n)
		}
		body, _ := json.Marshal(rec)
		putFile(t, filepath.Join(state, "delegate-host-claude.json"), string(body))
		return a, b
	}
	off := func(t *testing.T, dir string) {
		t.Setenv("CLAUDE_CONFIG_DIR", dir)
		runCLI(t, 0, "delegate", "claude", "off")
	}
	clean := func(t *testing.T, dir string) {
		t.Helper()
		if s := slurp(filepath.Join(dir, "settings.json")); strings.Contains(s, "CLAUDE_CODE_SUBAGENT") || strings.Contains(s, "routing-pointer") {
			t.Errorf("%s keeps our settings:\n%s", dir, s)
		}
	}
	t.Run("its own folder", func(t *testing.T) {
		a, b := old(t, false)
		off(t, a)
		clean(t, a)
		off(t, b)
		if !strings.Contains(slurp(filepath.Join(b, "settings.json")), "opus") {
			t.Error("removed the user's value from a folder that never had helpers")
		}
	})
	t.Run("another folder off first", func(t *testing.T) {
		a, b := old(t, false)
		off(t, b)
		if slurp(filepath.Join(b, "settings.json")) != userB {
			t.Errorf("b changed: %s", slurp(filepath.Join(b, "settings.json")))
		}
		off(t, "") // the default folder never had helpers either
		off(t, a)
		clean(t, a)
	})
	for _, order := range [][2]int{{0, 1}, {1, 0}} {
		t.Run("both on", func(t *testing.T) {
			a, b := old(t, true)
			dirs := []string{a, b}
			off(t, dirs[order[0]])
			off(t, dirs[order[1]])
			clean(t, a)
			clean(t, b)
		})
	}
	t.Run("on again before off", func(t *testing.T) {
		a, _ := old(t, false)
		t.Setenv("CLAUDE_CONFIG_DIR", a)
		runCLI(t, 0, "delegate", "claude", "on")
		off(t, a)
		clean(t, a)
	})
}

// Skills: the custom folder for Claude, ~/.claude/skills for the agents that read
// it; uninstall cleans both; a linked skill folder stays a link.
func TestCustomClaudeFolderSkills(t *testing.T) {
	home, bin := machineEnv(t)
	fakeAgents(t, bin, "devin")
	custom := filepath.Join(home, "work")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	own := filepath.Join(custom, "skills", "ctx-optimize")
	shared := filepath.Join(home, ".claude", "skills", "ctx-optimize")
	runCLI(t, 0, "install", "--devin")
	if _, err := os.Stat(filepath.Join(shared, "SKILL.md")); err != nil {
		t.Fatalf("devin's skill left ~/.claude/skills: %v", err)
	}
	if _, err := os.Stat(own); err == nil {
		t.Fatal("install --devin wrote into the custom Claude folder")
	}
	// The 0.22.0 workaround: the custom skill folder links to the shared one.
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, own); err != nil {
		t.Skip("no symlinks here")
	}
	putFile(t, filepath.Join(shared, "SKILL.md"), slurp(filepath.Join(shared, "SKILL.md"))+"stale\n")
	putFile(t, filepath.Join(home, ".claude", "CLAUDE.md"), "home text\n")
	putFile(t, filepath.Join(custom, "CLAUDE.md"), "work text\n")
	runCLI(t, 0, "install", "--claude")
	if st, err := os.Lstat(own); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the linked skill folder is no longer a link")
	}
	if strings.HasSuffix(slurp(filepath.Join(shared, "SKILL.md")), "stale\n") {
		t.Fatal("not written through the link")
	}
	if slurp(filepath.Join(home, ".claude", "CLAUDE.md")) != "home text\n" {
		t.Fatal("install added a rule to ~/.claude/CLAUDE.md")
	}
	runCLI(t, 0, "uninstall")
	for _, p := range []string{own, shared} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("uninstall left %s", p)
		}
	}
	for p, want := range map[string]string{filepath.Join(home, ".claude", "CLAUDE.md"): "home text\n", filepath.Join(custom, "CLAUDE.md"): "work text\n"} {
		if got := slurp(p); strings.TrimSpace(got) != strings.TrimSpace(want) {
			t.Errorf("%s after uninstall: %q", p, got)
		}
	}
}

// A linked skills folder (not only the skill itself) is written through.
func TestInstallThroughLinkedSkillsFolder(t *testing.T) {
	home, _ := machineEnv(t)
	real, link := filepath.Join(home, "dotfiles", "skills"), filepath.Join(home, ".claude", "skills")
	for _, d := range []string{real, filepath.Dir(link)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here")
	}
	runCLI(t, 0, "install", "--claude", "--skills")
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("skills is no longer a link")
	}
	if _, err := os.Stat(filepath.Join(real, "ctx-optimize", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

// A later client run with CLAUDE_CONFIG_DIR adds the skill there, unless the user
// had uninstalled it from ~/.claude.
func TestTopUpCustomClaudeFolder(t *testing.T) {
	for _, uninstalled := range []bool{false, true} {
		home, _ := firstRunHome(t)
		onlyClients(t, "claude")
		t.Setenv(assumeTTYEnv, "1")
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		runRaw(t, "status")
		if uninstalled {
			runCLI(t, 0, "uninstall")
		}
		t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "work"))
		runRaw(t, "status")
		_, err := os.Stat(filepath.Join(home, "work", "skills", "ctx-optimize", "SKILL.md"))
		if (err == nil) == uninstalled {
			t.Errorf("uninstalled=%v: skill in the custom folder = %v", uninstalled, err == nil)
		}
	}
}

func TestExternalWorkerName(t *testing.T) {
	machineEnv(t)
	for _, name := range []string{"output_delegation", "external-worker"} {
		out, _ := runCLI(t, 0, "config", name, "on")
		if !strings.HasPrefix(out, "external-worker = on") {
			t.Fatalf("%s on: %q", name, out)
		}
		for _, read := range []string{"output_delegation", "external-worker"} {
			if o, _ := runCLI(t, 0, "config", read); strings.TrimSpace(o) != "on" {
				t.Fatalf("%s: %q", read, o)
			}
		}
		if raw := slurp(filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "config.json")); !strings.Contains(raw, `"output_delegation": "on"`) || strings.Contains(raw, "external") {
			t.Fatalf("stored key changed: %s", raw)
		}
		runCLI(t, 0, "config", name, "unset")
	}
	if list, _ := runCLI(t, 0, "config"); !strings.Contains(list, "external-worker = off") || strings.Contains(list, "output_delegation") {
		t.Fatal(list)
	}
	for _, wrong := range []string{"output-delegation", "output_delegate"} {
		runCLI(t, 1, "config", wrong, "on")
	}
}
