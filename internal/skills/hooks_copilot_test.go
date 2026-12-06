package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copilotDir(t *testing.T) string {
	t.Helper()
	d, err := CopilotHooksDir()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCopilotHomeHonoursCOPILOT_HOME(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COPILOT_HOME", "")
	if d := copilotDir(t); d != filepath.Join(home, ".copilot", "hooks") {
		t.Fatalf("default: %s", d)
	}
	alt := t.TempDir()
	t.Setenv("COPILOT_HOME", alt)
	if d := copilotDir(t); d != filepath.Join(alt, "hooks") {
		t.Fatalf("COPILOT_HOME: %s", d)
	}
	p, changed, err := InstallCopilotHook()
	if err != nil || !changed || !strings.HasPrefix(p, alt) {
		t.Fatalf("the sessionStart pointer must follow COPILOT_HOME: %s %v %v", p, changed, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".copilot")); err == nil {
		t.Fatal("nothing may land in the real ~/.copilot when COPILOT_HOME is set")
	}
}

func TestCopilotCompressFileShapeIsFailSafeAndIdempotent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COPILOT_HOME", "")
	p, changed, err := InstallCopilotCompress()
	if err != nil || !changed {
		t.Fatalf("first install: %v %v", changed, err)
	}
	first, _ := os.ReadFile(p)
	if _, changed, err := InstallCopilotCompress(); err != nil || changed {
		t.Fatalf("second install must be a no-op: %v %v", changed, err)
	}
	var doc struct {
		Version int                         `json:"version"`
		Hooks   map[string][]map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal(first, &doc); err != nil || doc.Version != 1 {
		t.Fatalf("not a version-1 hook file: %v\n%s", err, first)
	}
	post, pre := doc.Hooks["postToolUse"], doc.Hooks["preToolUse"]
	if len(post) != 1 || len(pre) != 1 || len(doc.Hooks) != 2 {
		t.Fatalf("want exactly one postToolUse and one preToolUse entry:\n%s", first)
	}
	if post[0]["bash"] != CopilotPostToolCommand || post[0]["powershell"] != CopilotPostToolCommand || post[0]["matcher"] != CopilotPostMatcher {
		t.Fatalf("postToolUse entry: %v", post[0])
	}
	// preToolUse is FAIL-CLOSED on Copilot: a missing binary or a crash denies the tool call, so the
	// commands must always exit 0 on both shells, and only the view tool is matched.
	if pre[0]["matcher"] != "view" || !strings.HasSuffix(pre[0]["bash"].(string), "|| true") || pre[0]["powershell"] != CopilotPreToolPowerShell || !strings.HasSuffix(pre[0]["powershell"].(string), "finally { exit 0 }") {
		t.Fatalf("preToolUse entry must never fail the call: %v", pre[0])
	}
	for _, e := range []map[string]any{post[0], pre[0]} {
		if !strings.Contains(e["bash"].(string), "--host copilot") || e["timeoutSec"] == nil {
			t.Fatalf("entry lacks --host copilot or a timeout: %v", e)
		}
	}
}

func TestCopilotCompressRefusesAForeignFileAndUninstallRemovesOnlyOurs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COPILOT_HOME", "")
	dir := copilotDir(t)
	os.MkdirAll(dir, 0o755)
	mine := filepath.Join(dir, "mine.json")
	os.WriteFile(mine, []byte(`{"version":1,"hooks":{"sessionEnd":[{"type":"command","bash":"echo bye"}]}}`), 0o644)
	foreign := filepath.Join(dir, copilotCompressFile)
	os.WriteFile(foreign, []byte(`{"version":1,"hooks":{}}`), 0o644)
	if _, _, err := InstallCopilotCompress(); err == nil || !strings.Contains(err.Error(), "not ctx-optimize's") {
		t.Fatalf("a file of that name that is not ours must be refused: %v", err)
	}
	if b, _ := os.ReadFile(foreign); string(b) != `{"version":1,"hooks":{}}` {
		t.Fatal("the foreign file was modified")
	}
	os.Remove(foreign)
	if _, _, err := InstallCopilotCompress(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := InstallCopilotHook(); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveHooks()
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 {
		t.Fatalf("want both of our files removed, got %v", removed)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("the user's own hook file must survive uninstall")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("only the user's file may remain: %v", ents)
	}
}

// A user's own file that merely mentions ctx-optimize (or mixes one of our commands with theirs)
// is neither overwritten nor deleted by install/uninstall.
func TestCopilotOwnershipIsContentNotAMention(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COPILOT_HOME", "")
	dir := copilotDir(t)
	os.MkdirAll(dir, 0o755)
	cases := map[string]string{
		copilotSessionFile:  `{"version":1,"hooks":{"sessionStart":[{"type":"command","bash":"echo notes about ctx-optimize >> ~/log"}]}}`,
		copilotCompressFile: `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot"},{"type":"command","bash":"./my-audit.sh"}]}}`,
	}
	for name, body := range cases {
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	if _, _, err := InstallCopilotCompress(); err == nil {
		t.Fatal("a user file mixing our command with theirs must be refused, not overwritten")
	}
	removed, err := RemoveHooks()
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 {
		t.Fatalf("nothing of the user's may be removed: %v", removed)
	}
	for name, body := range cases {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != body {
			t.Fatalf("%s was modified", name)
		}
	}
}

// What an older ctx-optimize wrote (plain "; exit 0" PowerShell line) is still recognised as ours and upgraded in place.
func TestCopilotOlderOwnFileIsUpgradedInPlace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COPILOT_HOME", "")
	dir := copilotDir(t)
	os.MkdirAll(dir, 0o755)
	old := `{"version":1,"hooks":{"preToolUse":[{"type":"command","matcher":"view","bash":"ctx-optimize hook pre-tool --host copilot || true","powershell":"ctx-optimize hook pre-tool --host copilot; exit 0"}]}}`
	p := filepath.Join(dir, copilotCompressFile)
	os.WriteFile(p, []byte(old), 0o644)
	if _, changed, err := InstallCopilotCompress(); err != nil || !changed {
		t.Fatalf("an older file of ours must be upgraded: changed=%v err=%v", changed, err)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "finally") {
		t.Fatal("not upgraded")
	}
}

// The PowerShell pre-tool line reaches "exit 0" through finally, whatever the command does, and
// cannot be derailed by $ErrorActionPreference = 'Stop' set elsewhere.
func TestCopilotPreToolPowerShellAlwaysExitsZero(t *testing.T) {
	ps := CopilotPreToolPowerShell
	for _, want := range []string{"$ErrorActionPreference = 'SilentlyContinue'", "try {", CopilotPreToolCommand, "} catch { }", "finally { exit 0 }"} {
		if !strings.Contains(ps, want) {
			t.Fatalf("%q missing from %q", want, ps)
		}
	}
	if strings.Index(ps, "$ErrorActionPreference") > strings.Index(ps, CopilotPreToolCommand) {
		t.Fatal("the error preference must be set before the command runs")
	}
	doc, _ := json.Marshal(copilotCompressDoc())
	if !strings.Contains(string(doc), "finally") {
		t.Fatal("the hook file does not carry the wrapped PowerShell line")
	}
}

// Ownership is exact: a command that chains one of ours with the user's, an entry with no command at all, or a
// hooks event with no entries is not ours, in install and in uninstall.
func TestCopilotChainedOrCommandlessEntriesAreNotOurs(t *testing.T) {
	cases := map[string]string{
		"chained after ours":                  `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot; my-linter"}]}}`,
		"chained before ours":                 `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"my-linter && ctx-optimize hook post-tool --host copilot"}]}}`,
		"an entry without a command":          `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot"},{"type":"prompt","text":"hi"}]}}`,
		"an empty event":                      `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot"}],"sessionEnd":[]}}`,
		"our command plus the user's env":     `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot","env":{"X":"1"}}]}}`,
		"our command plus the user's cwd":     `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot","cwd":"/work"}]}}`,
		"our command with the user's timeout": `{"version":1,"hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot","timeoutSec":120}]}}`,
		"our command with the user's matcher": `{"version":1,"hooks":{"postToolUse":[{"type":"command","matcher":"bash","bash":"ctx-optimize hook post-tool --host copilot"}]}}`,
		"a top-level key of the user's":       `{"version":1,"note":"mine","hooks":{"postToolUse":[{"type":"command","bash":"ctx-optimize hook post-tool --host copilot"}]}}`,
		"powershell chained":                  `{"version":1,"hooks":{"preToolUse":[{"type":"command","bash":"ctx-optimize hook pre-tool --host copilot || true","powershell":"ctx-optimize hook pre-tool --host copilot; Remove-Item x"}]}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("COPILOT_HOME", "")
			dir := copilotDir(t)
			os.MkdirAll(dir, 0o755)
			for _, f := range []string{copilotCompressFile, copilotSessionFile} {
				os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644)
			}
			if _, _, err := InstallCopilotCompress(); err == nil {
				t.Fatal("install must refuse to overwrite it")
			}
			if removed, err := RemoveHooks(); err != nil || len(removed) != 0 {
				t.Fatalf("uninstall must not delete it: %v %v", removed, err)
			}
			for _, f := range []string{copilotCompressFile, copilotSessionFile} {
				if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != body {
					t.Fatalf("%s changed", f)
				}
			}
		})
	}
}
