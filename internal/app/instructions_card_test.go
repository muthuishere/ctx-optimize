package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cardBytes(t *testing.T, repo string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, ".ctxoptimize", "instructions.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ADR 2026-11-29-stable-instructions-card (#19): `up` must not undo a team's
// edits to the committed card at the same version, and `--instructions NONE`
// must never write it.
func TestUpLeavesEditedCardAlone(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	writeRepoAt(t, repo, map[string]string{
		"a.go":                     "package a\n\nfunc Real() {}\n",
		".ctxoptimize/config.json": `{"name":"card"}`,
	})
	runCLI(t, 0, "up", "--path", repo)
	edited := strings.ReplaceAll(cardBytes(t, repo), "\u2014", ":")
	p := filepath.Join(repo, ".ctxoptimize", "instructions.md")
	if err := os.WriteFile(p, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	runCLI(t, 0, "up", "--path", repo)
	if cardBytes(t, repo) != edited {
		t.Fatal("up rewrote an edited card at the same version")
	}
	runCLI(t, 0, "up", "--path", repo, "--instructions", "NONE")
	if cardBytes(t, repo) != edited {
		t.Fatal("up --instructions NONE rewrote the card")
	}
}

func TestUpInstructionsNoneNeverCreatesCard(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	writeRepoAt(t, repo, map[string]string{
		"a.go":                     "package a\n\nfunc Real() {}\n",
		".ctxoptimize/config.json": `{"name":"card"}`,
	})
	runCLI(t, 0, "up", "--path", repo, "--instructions", "NONE")
	if _, err := os.Stat(filepath.Join(repo, ".ctxoptimize", "instructions.md")); !os.IsNotExist(err) {
		t.Fatalf("--instructions NONE created the card: %v", err)
	}
}

func TestUpHonoursInstructionsFalseInConfig(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	writeRepoAt(t, repo, map[string]string{
		"a.go":                     "package a\n\nfunc Real() {}\n",
		".ctxoptimize/config.json": `{"name":"card","instructions":false}`,
	})
	runCLI(t, 0, "up", "--path", repo)
	if _, err := os.Stat(filepath.Join(repo, ".ctxoptimize", "instructions.md")); !os.IsNotExist(err) {
		t.Fatalf("instructions:false still created the card: %v", err)
	}
}

// The effective choice (flag, else project, else global) decides, the same
// resolution init uses for the CLAUDE.md/AGENTS.md pointer.
func TestUpSkipsCardWhenProjectOrGlobalChoiceIsNone(t *testing.T) {
	for _, tc := range []struct{ name, projCfg, global string }{
		{"project", `{"name":"card","instructions":"NONE"}`, ""},
		{"global", `{"name":"card"}`, `{"instructions":"NONE"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			storeRoot := t.TempDir()
			t.Setenv("CTX_OPTIMIZE_STORE", storeRoot)
			if tc.global != "" {
				if err := os.WriteFile(filepath.Join(storeRoot, "config.json"), []byte(tc.global), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			writeRepoAt(t, repo, map[string]string{
				"a.go":                     "package a\n\nfunc Real() {}\n",
				".ctxoptimize/config.json": tc.projCfg,
			})
			runCLI(t, 0, "up", "--path", repo)
			if _, err := os.Stat(filepath.Join(repo, ".ctxoptimize", "instructions.md")); !os.IsNotExist(err) {
				t.Fatalf("%s NONE still created the card: %v", tc.name, err)
			}
		})
	}
}

// `config instructions false --project` sets the opt-out; no output ever
// carries the in-memory sentinel (NUL); any valid string clears it.
func TestConfigInstructionsFalseOptOut(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	writeRepoAt(t, repo, map[string]string{".ctxoptimize/config.json": `{"name":"card"}`})
	noNUL := func(s string) {
		t.Helper()
		if strings.ContainsRune(s, 0) {
			t.Fatalf("NUL in output: %q", s)
		}
	}
	out, _ := runCLI(t, 0, "config", "instructions", "false", "--project", "--path", repo)
	noNUL(out)
	raw, _ := os.ReadFile(filepath.Join(repo, ".ctxoptimize", "config.json"))
	if !strings.Contains(string(raw), `"instructions": false`) {
		t.Fatalf("opt-out not saved:\n%s", raw)
	}
	for _, args := range [][]string{{"config", "--path", repo}, {"config", "instructions", "--path", repo}} {
		out, _ := runCLI(t, 0, args...)
		noNUL(out)
		if !strings.Contains(out, "false") {
			t.Fatalf("%v should show false:\n%s", args, out)
		}
	}
	if _, errOut := runCLI(t, 1, "config", "instructions", "false"); strings.ContainsRune(errOut, 0) {
		t.Fatal("NUL in error")
	}
	runCLI(t, 0, "config", "instructions", "agents", "--project", "--path", repo)
	raw, _ = os.ReadFile(filepath.Join(repo, ".ctxoptimize", "config.json"))
	if !strings.Contains(string(raw), `"instructions": "AGENTS"`) {
		t.Fatalf("string did not clear the opt-out:\n%s", raw)
	}
}
