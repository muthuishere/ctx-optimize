package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readInstr(t *testing.T, repo string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(InstructionsFile)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEnsureInstructionsCreates(t *testing.T) {
	repo := t.TempDir()
	changed, err := ensureInstructions(repo, "0.5.0")
	if err != nil || !changed {
		t.Fatalf("create: changed=%v err=%v", changed, err)
	}
	s := readInstr(t, repo)
	if !strings.Contains(s, instrBeginPrefix+"0.5.0"+instrBeginSuffix) {
		t.Fatalf("version stamp missing:\n%s", s[:120])
	}
	// The card is self-contained: intent verbs, verify, sources, remote, up.
	for _, want := range []string{"change-plan", "verify", "adapters help", "ctx-optimize add BILLING_DB_URL",
		"~/.config/ctx-optimize/.env", "remote push", "ctx-optimize up", "grep"} {
		if !strings.Contains(s, want) {
			t.Fatalf("card missing %q", want)
		}
	}
	// Idempotent at the same version.
	if changed, err := ensureInstructions(repo, "0.5.0"); err != nil || changed {
		t.Fatalf("second run must be a no-op: changed=%v err=%v", changed, err)
	}
}

func TestEnsureInstructionsUpgradePreservesUserText(t *testing.T) {
	repo := t.TempDir()
	if _, err := ensureInstructions(repo, "0.5.0"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(repo, filepath.FromSlash(InstructionsFile))
	s := readInstr(t, repo)
	// User edits OUTSIDE the managed block.
	edited := "# Team notes\n\nour billing DB is the read replica\n\n" + s + "\n## Appendix\nlocal quirks\n"
	if err := os.WriteFile(p, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := ensureInstructions(repo, "0.6.0")
	if err != nil || !changed {
		t.Fatalf("upgrade: changed=%v err=%v", changed, err)
	}
	got := readInstr(t, repo)
	if !strings.Contains(got, "our billing DB is the read replica") || !strings.Contains(got, "local quirks") {
		t.Fatalf("user text outside the block lost:\n%s", got)
	}
	if !strings.Contains(got, instrBeginPrefix+"0.6.0"+instrBeginSuffix) {
		t.Fatal("block not upgraded to the new stamp")
	}
	if strings.Count(got, instrBeginPrefix) != 1 || strings.Count(got, instrEnd) != 1 {
		t.Fatal("managed block must stay single")
	}
}

func TestEnsureInstructionsUpgradeOnly(t *testing.T) {
	repo := t.TempDir()
	if _, err := ensureInstructions(repo, "9.9.9"); err != nil {
		t.Fatal(err)
	}
	// An older binary (incl. a 0.0.0-dev build) must never rewrite it.
	for _, older := range []string{"0.5.0", "0.0.0-dev"} {
		changed, err := ensureInstructions(repo, older)
		if err != nil || changed {
			t.Fatalf("older binary %s rewrote a newer file: changed=%v err=%v", older, changed, err)
		}
	}
	if !strings.Contains(readInstr(t, repo), instrBeginPrefix+"9.9.9"+instrBeginSuffix) {
		t.Fatal("newer stamp lost")
	}
}

func TestEnsureInstructionsRemovedBlockIsUserOwned(t *testing.T) {
	repo := t.TempDir()
	if _, err := ensureInstructions(repo, "0.5.0"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(repo, filepath.FromSlash(InstructionsFile))
	const user = "# our own doc, block deliberately deleted\n"
	if err := os.WriteFile(p, []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := ensureInstructions(repo, "9.9.9")
	if err != nil || changed {
		t.Fatalf("deleted block must stay deleted: changed=%v err=%v", changed, err)
	}
	if got := readInstr(t, repo); got != user {
		t.Fatalf("user-owned file touched:\n%s", got)
	}
}

func TestScaffoldWritesInstructions(t *testing.T) {
	repo := t.TempDir()
	if err := Scaffold(repo, "my-repo"); err != nil {
		t.Fatal(err)
	}
	s := readInstr(t, repo)
	if !strings.Contains(s, instrBeginPrefix) || !strings.Contains(s, "Pick by intent") {
		t.Fatalf("scaffold did not write the usage card:\n%.120s", s)
	}
}

func TestNewerVersion(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"0.5.0", "0.4.9", true},
		{"0.4.9", "0.5.0", false},
		{"0.5.0", "0.5.0", false},
		{"0.0.0-dev", "0.4.2", false},
		{"0.4.2", "0.0.0-dev", true},
		{"1.0.0", "0.99.99", true},
		{"garbage", "0.1.0", false},
	} {
		if got := newerVersion(tc.a, tc.b); got != tc.want {
			t.Fatalf("newerVersion(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// The card is where a repo learns it can teach the binary a boundary the
// shipped rules do not cover. That door is the whole answer to "the picture is
// missing my queue / my cache / my SDK", and it was documented nowhere — the
// card covered sources, remote, verify and tool choice and never mentioned it.
func TestCardDocumentsBoundaryAuthoring(t *testing.T) {
	repo := t.TempDir()
	if _, err := EnsureInstructions(repo); err != nil {
		t.Fatal(err)
	}
	card, err := os.ReadFile(filepath.Join(repo, ".ctxoptimize", "instructions.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		".ctxoptimize/boundaries.json", // where it goes
		"BY ID",                        // how it merges, and how to override a shipped rule
		"verify",                       // the gate that holds a rule to its own evidence
		"never claims EXTRACTED",       // the tier rule that keeps an unmeasured rule honest
	} {
		if !strings.Contains(string(card), want) {
			t.Errorf("the card never mentions %q — a reader cannot find the authoring door", want)
		}
	}
}

// ADR 2026-11-29-stable-instructions-card (#19): at the SAME version the file
// is the team's. Editing the card body inside the markers (e.g. em-dashes ->
// colons for a house-style CI rule) must survive a re-run byte-for-byte.
func TestEnsureInstructionsSameVersionKeepsEditedBlock(t *testing.T) {
	repo := t.TempDir()
	if _, err := ensureInstructions(repo, "0.5.0"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(repo, filepath.FromSlash(InstructionsFile))
	edited := strings.ReplaceAll(readInstr(t, repo), "\u2014", ":")
	if edited == readInstr(t, repo) {
		t.Fatal("test premise: the template should contain an em-dash")
	}
	if err := os.WriteFile(p, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := ensureInstructions(repo, "0.5.0")
	if err != nil || changed {
		t.Fatalf("same version must not write: changed=%v err=%v", changed, err)
	}
	if got := readInstr(t, repo); got != edited {
		t.Fatal("same-version run rewrote a team-edited card body")
	}
}

// "instructions": false in config.json is the opt-out for teams that curate
// the card: nothing is created, nothing is upgraded.
func TestEnsureInstructionsOptOutFalse(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, FileName), []byte(`{"name":"x","instructions":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := ensureInstructions(repo, "0.5.0"); err != nil || changed {
		t.Fatalf("opt-out must not create the card: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(InstructionsFile))); !os.IsNotExist(err) {
		t.Fatalf("card exists despite opt-out: %v", err)
	}
	// An existing older card is left alone too.
	if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(InstructionsFile)), []byte(instructionsBlock("0.1.0")), 0o644); err != nil {
		t.Fatal(err)
	}
	before := readInstr(t, repo)
	if changed, err := ensureInstructions(repo, "0.9.0"); err != nil || changed {
		t.Fatalf("opt-out must not upgrade: changed=%v err=%v", changed, err)
	}
	if readInstr(t, repo) != before {
		t.Fatal("opt-out card was rewritten")
	}
}

// The bool must survive an unrelated Save, and the string form keeps working.
func TestConfigInstructionsFalseRoundTrip(t *testing.T) {
	repo := t.TempDir()
	if err := Save(repo, &Config{Name: "x", Instructions: InstructionsOff}); err != nil {
		t.Fatal(err)
	}
	c, err := Load(repo)
	if err != nil || !c.CardOff() || c.Choice() != "" {
		t.Fatalf("false lost on round trip: %+v err=%v", c, err)
	}
	c.Name = "y"
	if err := Save(repo, c); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(repo, FileName))
	if !strings.Contains(string(raw), `"instructions": false`) {
		t.Fatalf("false not re-emitted:\n%s", raw)
	}
	if err := Save(repo, &Config{Name: "x", Instructions: "AGENTS"}); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(repo); err != nil || c.CardOff() || c.Choice() != "AGENTS" {
		t.Fatalf("string form broken: %+v err=%v", c, err)
	}
}

// The opt-out type must not reorder config.json: committed configs get no
// noise diff on the next Save, and the key keeps its struct position.
func TestConfigSaveKeyOrderAndStability(t *testing.T) {
	repo := t.TempDir()
	cfg := &Config{Name: "x", Instructions: "CLAUDE", Skills: "ALL", Hooks: "NONE"}
	if err := Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(repo, FileName))
	s := string(first)
	iName, iInstr, iSkills, iHooks := strings.Index(s, `"name"`), strings.Index(s, `"instructions"`), strings.Index(s, `"skills"`), strings.Index(s, `"hooks"`)
	if !(iName >= 0 && iName < iInstr && iInstr < iSkills && iSkills < iHooks) {
		t.Fatalf("key order moved:\n%s", s)
	}
	c, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(repo, c); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(filepath.Join(repo, FileName)); string(second) != s {
		t.Fatalf("Load+Save changed bytes:\n%s\n---\n%s", s, second)
	}
	// Same position when the opt-out is set.
	cfg.Instructions = InstructionsOff
	if err := Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	off, _ := os.ReadFile(filepath.Join(repo, FileName))
	if strings.Replace(s, `"instructions": "CLAUDE"`, `"instructions": false`, 1) != string(off) {
		t.Fatalf("false not in the same position:\n%s", off)
	}
}
