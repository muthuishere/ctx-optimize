package delegatehost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgyAgentsTiersIdempotenceAndRemoval(t *testing.T) {
	dir := t.TempDir()
	a := &AgyAdapter{ConfigDir: filepath.Join(dir, ".gemini"), StateDir: filepath.Join(dir, "state")}
	if err := os.MkdirAll(a.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(a.agentsDir(), "mine.md")
	if err := os.MkdirAll(a.agentsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("---\nname: mine\n---\nx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := a.Apply(a.DefaultConfig(), false)
	if err != nil || !rep.Changed || len(rep.Actions) != 4 {
		t.Fatalf("apply: %v %+v", err, rep)
	}
	for name, model := range map[string]string{"ctx-scout": "flash_lite", "ctx-builder": "flash", "ctx-researcher": "flash", "ctx-verifier": "inherit"} {
		b, err := os.ReadFile(filepath.Join(a.agentsDir(), name+".md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"name: " + name + "\n", "model: " + model + "\n", "subagent: true\n", "mainAgent: false\n", ManagedMarker} {
			if !strings.Contains(string(b), want) {
				t.Fatalf("%s lacks %q:\n%s", name, want, b)
			}
		}
	}
	if rep, err = a.Apply(a.DefaultConfig(), false); err != nil || rep.Changed {
		t.Fatalf("second apply must change nothing: %v %+v", err, rep)
	}
	bad := a.DefaultConfig()
	rc := bad.Roles["ctx-scout"]
	rc.Model = "gemini-4-hydrogen-low"
	bad.Roles["ctx-scout"] = rc
	if _, err := a.Apply(bad, false); err == nil {
		t.Fatal("a model agy would skip the agent for must be refused")
	}
	if _, err := a.Remove(false); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(a.agentsDir())
	if len(ents) != 1 || ents[0].Name() != "mine.md" {
		t.Fatalf("remove must leave only the user's agent: %v", ents)
	}
}
