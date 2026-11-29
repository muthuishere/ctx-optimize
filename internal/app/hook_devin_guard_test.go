package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/skills"
)

func writeDevinCfg(t *testing.T, xdg, cmd string) {
	t.Helper()
	p := filepath.Join(xdg, "devin", "config.json")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	body := `{"hooks":{}}`
	if cmd != "" {
		body = `{"hooks":{"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"` + cmd + `"}]}],"PreToolUse":[{"matcher":"read","hooks":[{"type":"command","command":"` + strings.Replace(cmd, "post-tool", "pre-tool", 1) + `"}]}]}}`
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDevinRunsItsOwnMatrix(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cases := []struct {
		name, cfg, devinEnv, transcript string
		args                            []string
		want                            bool
	}{
		{"devin host, both installed: claude entry steps aside", skills.DevinPostToolCommand, "/w", "", nil, true},
		{"devin's own entry always runs", skills.DevinPostToolCommand, "/w", "", []string{"--host", "devin"}, false},
		{"only claude installed: claude entry runs under devin", "", "/w", "", nil, false},
		{"old unflagged devin entry: no skip (would drop both)", skills.PostToolCommand, "/w", "", nil, false},
		{"claude host: never skip", skills.DevinPostToolCommand, "", "/t.jsonl", nil, false},
		{"claude inside a devin shell: has transcript, runs", skills.DevinPostToolCommand, "/w", "/t.jsonl", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			writeDevinCfg(t, xdg, c.cfg)
			t.Setenv("DEVIN_PROJECT_DIR", c.devinEnv)
			if got := devinRunsItsOwn(c.args, c.transcript, "PostToolUse", skills.DevinPostToolCommand); got != c.want {
				t.Fatalf("post: got %v want %v", got, c.want)
			}
			if got := devinRunsItsOwn(c.args, c.transcript, "PreToolUse", skills.DevinPreToolCommand); got != c.want {
				t.Fatalf("pre: got %v want %v", got, c.want)
			}
		})
	}
}

// End to end through cmdHook: a big Devin exec result with both entries yields
// output (and a stats row) only from the flagged call.
func TestDevinDoubleHookOneDecision(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("DEVIN_PROJECT_DIR", t.TempDir())
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	seedAllOn(store)
	writeDevinCfg(t, xdg, skills.DevinPostToolCommand)
	body := plainLog(2000)
	op := devinOverflow(t, body)
	view := "<file-view>\n" + body[:9000] + "\n</file-view>\nfull output at " + op
	payload := toolPayload("grep", map[string]any{"pattern": "x"}, map[string]any{"success": true, "output": view, "error": nil, "overflow_path": op}, nil)
	var claudeOut, devinOut bytes.Buffer
	_ = cmdHook([]string{"post-tool"}, &claudeOut, strings.NewReader(payload))
	_ = cmdHook([]string{"post-tool", "--host", "devin"}, &devinOut, strings.NewReader(payload))
	if claudeOut.Len() != 0 {
		t.Fatalf("claude-settings entry wrote output under devin: %s", claudeOut.String())
	}
	if devinOut.Len() == 0 {
		t.Fatal("devin's own entry did not compress")
	}
	rows := 0
	filepath.Walk(store, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && filepath.Base(p) == "compress.ndjson" {
			b, _ := os.ReadFile(p)
			rows += strings.Count(string(b), "\"decision\"")
		}
		return nil
	})
	if rows != 1 {
		t.Fatalf("want 1 stats row, got %d", rows)
	}
}
