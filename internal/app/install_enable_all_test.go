package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/switches"
)

func globalSwitches(t *testing.T) switches.Values {
	t.Helper()
	return switches.Load(os.Getenv("CTX_OPTIMIZE_STORE"), "").Global
}

func TestInstallEnableAllEveryAgentTwice(t *testing.T) {
	home, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, everyAgent...)
	out, _ := runCLI(t, 0, "install", "--enable-all")
	g := globalSwitches(t)
	if g.InputCompression != "on" || g.ImageCompression != "on" || g.Shunt != "on" {
		t.Fatalf("switches %+v\n%s", g, out)
	}
	if g.OutputDelegation != "" || g.CompressAudit != "" {
		t.Fatalf("external-worker or audit was touched: %+v", g)
	}
	for host, got := range results(t, 0) {
		if got != "on" {
			t.Errorf("helpers %s: %s", host, got)
		}
	}
	s := slurp(filepath.Join(home, ".claude", "settings.json"))
	for _, want := range []string{"hook post-tool", "hook pre-tool", "hook shunt", "hook-context"} {
		if !strings.Contains(s, want) {
			t.Errorf("claude settings lack %q", want)
		}
	}
	age(filepath.Dir(home))
	before := fileState(t, filepath.Dir(home))
	out, _ = runCLI(t, 0, "install", "--enable-all")
	if !strings.Contains(out, "already on") {
		t.Fatal(out)
	}
	after := fileState(t, filepath.Dir(home))
	for p, v := range before { // skill files are refreshed by every install; compare content
		if body(after[p]) != body(v) {
			t.Errorf("second run changed %s", p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("second run created %s", p)
		}
	}
}

func body(state string) string { _, b, _ := strings.Cut(state, "\n"); return b }

func TestInstallEnableAllNamedAgentOnly(t *testing.T) {
	home, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, everyAgent...)
	out, _ := runCLI(t, 0, "install", "--claude", "--enable-all")
	if !strings.Contains(out, "machine-wide switches") {
		t.Fatal(out)
	}
	for host, got := range results(t, 0) {
		if want := map[bool]string{true: "on", false: "off"}[host == "claude"]; got != want {
			t.Errorf("helpers %s: %s, want %s", host, got, want)
		}
	}
	for p := range fileState(t, home) {
		if rel, _ := filepath.Rel(home, p); !strings.HasPrefix(rel, ".claude") && !strings.HasPrefix(rel, "ctxoptimize") {
			t.Errorf("wrote for another agent: %s", rel)
		}
	}
}

func TestInstallPlainLeavesOptionalPartsOff(t *testing.T) {
	_, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, "claude")
	runCLI(t, 0, "install", "--claude")
	if g := globalSwitches(t); g != (switches.Values{}) {
		t.Fatalf("%+v", g)
	}
	if got := results(t, 0)["claude"]; got != "off" {
		t.Fatal(got)
	}
}

func TestInstallEnableAllDryRunAndRefusalsWriteNothing(t *testing.T) {
	home, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, everyAgent...)
	before := fileState(t, filepath.Dir(home))
	out, _ := runCLI(t, 0, "install", "--enable-all", "--dry-run")
	for _, want := range []string{"would install for: claude", "would turn on", "would change", "nothing was written"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}
	runCLI(t, 1, "install", "--dry-run")
	runCLI(t, 1, "install", "--enable-all", "--hooks")
	runCLI(t, 1, "install", "--enable-all", "claude")
	sameFiles(t, "dry run and refusals", before, fileState(t, filepath.Dir(home)))
}

func TestInstallEnableAllCodexHasOnlyTheSkill(t *testing.T) {
	_, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, "codex", "claude")
	out, _ := runCLI(t, 0, "install", "--codex", "--enable-all")
	if strings.Count(out, "codex    not supported") != 3 {
		t.Fatal(out)
	}
	if g := globalSwitches(t); g != (switches.Values{}) {
		t.Fatalf("codex alone turned on machine switches: %+v", g)
	}
}

// One part fails: the others still run and the exit status says so.
func TestInstallEnableAllCarriesOnAfterAFailure(t *testing.T) {
	home, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, "claude")
	mine := filepath.Join(home, ".claude", "agents", "ctx-scout.md")
	putFile(t, mine, "mine\n")
	_, errOut := runCLI(t, 1, "install", "--claude", "--enable-all")
	if !strings.Contains(errOut, "failed: helper agents") {
		t.Fatal(errOut)
	}
	if g := globalSwitches(t); g.InputCompression != "on" || g.Shunt != "on" || slurp(mine) != "mine\n" {
		t.Fatalf("%+v %q", g, slurp(mine))
	}
}

func TestInstallEnableAllUnreadableSettingsIsAFailure(t *testing.T) {
	home, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, "claude")
	putFile(t, filepath.Join(home, ".claude", "settings.json"), "{broken")
	_, errOut := runCLI(t, 1, "install", "--claude", "--enable-all")
	for _, want := range []string{"skill and hook", "compression", "helper agents", "large-read gate"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("lacks %q: %s", want, errOut)
		}
	}
}

// A saved "fix advisor" choice belongs to delegate claude on; this never acts on it.
func TestInstallEnableAllKeepsTheAdvisorModel(t *testing.T) {
	home, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, "claude")
	settings := filepath.Join(home, ".claude", "settings.json")
	putFile(t, settings, "{}\n")
	runCLI(t, 0, "delegate", "claude", "on", "--fix-advisor")
	runCLI(t, 0, "delegate", "claude", "off")
	putFile(t, settings, "{\"model\":\"opus\",\"advisorModel\":\"fable\"}\n")
	runCLI(t, 0, "install", "--claude", "--enable-all")
	if s := slurp(settings); !strings.Contains(s, "advisorModel") {
		t.Fatalf("advisorModel removed:\n%s", s)
	}
}

func TestInstallEnableAllCustomClaudeFolder(t *testing.T) {
	home, bin := machineEnv(t)
	t.Chdir(t.TempDir())
	fakeAgents(t, bin, "claude")
	custom := filepath.Join(home, "work-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	runCLI(t, 0, "install", "--claude", "--enable-all")
	for _, p := range []string{"skills/ctx-optimize/SKILL.md", "agents/ctx-scout.md", "settings.json", "CLAUDE.md"} {
		if _, err := os.Stat(filepath.Join(custom, p)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Error("~/.claude was created")
	}
}
