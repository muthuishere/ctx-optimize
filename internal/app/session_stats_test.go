package app

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/compressstats"
)

// statsEvents reads what the hooks recorded in the test store.
func statsEvents(t *testing.T, root string) []compressstats.Event {
	t.Helper()
	f, err := os.Open(compressstats.Path(root))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []compressstats.Event
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e compressstats.Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("bad ndjson line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

func statsBashPayload(cmd, stdout string) string {
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Bash",
		"tool_input":    map[string]any{"command": cmd},
		"tool_response": map[string]any{"stdout": stdout, "stderr": "", "interrupted": false, "isImage": false},
		"session_id":    "claude-sess-1"})
	return string(b)
}

func TestHookRecordsExactlyOneDecisionPerCall(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	big := manyLines(600)

	cases := []struct {
		name, payload, event, outcome, reason string
	}{
		{"devin compressed", devinPayload("make", devinWrap(big, "0"), nil), "post-tool", "compressed", "compressed"},
		{"devin failed", devinPayload("make", devinWrap(big, "1"), map[string]any{"success": false}), "post-tool", "passthrough", "tool-failed"},
		{"devin small", devinPayload("make", devinWrap("ok", "0"), nil), "post-tool", "passthrough", "below-threshold"},
		{"claude compressed", statsBashPayload("make", big), "post-tool", "compressed", "compressed"},
		{"claude small", statsBashPayload("make", "ok"), "post-tool", "passthrough", "below-threshold"},
	}
	for i, c := range cases {
		before := len(statsEvents(t, root))
		runHook(t, c.payload, c.event)
		evs := statsEvents(t, root)
		if len(evs) != before+1 {
			t.Fatalf("%s: want exactly one new line, got %d", c.name, len(evs)-before)
		}
		e := evs[len(evs)-1]
		if e.Outcome != c.outcome || e.Reason != c.reason {
			t.Errorf("%s (#%d): got %s/%s, want %s/%s", c.name, i, e.Outcome, e.Reason, c.outcome, c.reason)
		}
		if c.outcome == "passthrough" && e.BytesOut != e.BytesShown {
			t.Errorf("%s: passthrough must return what was shown: out %d shown %d", c.name, e.BytesOut, e.BytesShown)
		}
	}
}

func TestHookLogsUnknownToolShapeAsPassthrough(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	b, _ := json.Marshal(map[string]any{"tool_name": "WebSearch", "tool_input": map[string]any{},
		"tool_response": map[string]any{"results": []any{"x"}}})
	if out := runHook(t, string(b), "post-tool"); out != "" {
		t.Fatalf("an unknown tool must pass through silently, got %q", out)
	}
	ev := statsEvents(t, root)
	if len(ev) != 1 || ev[0].Reason != "unknown-shape" || ev[0].Outcome != "passthrough" || ev[0].Tool != "other" {
		t.Fatalf("want one unknown-shape passthrough line, got %+v", ev)
	}
}

func TestHookNeverRecordsSecretsOrContent(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	secret := "sup3rsecretvalue"
	runHook(t, statsBashPayload("TOKEN="+secret+" make test", manyLines(600)), "post-tool")
	raw, err := os.ReadFile(compressstats.Path(root))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "mid row") || strings.Contains(string(raw), "huge row") {
		t.Fatalf("stats file leaked a secret or output content: %s", raw)
	}
	if !strings.Contains(string(raw), `"command":"make"`) {
		t.Fatalf("command head should be make: %s", raw)
	}
	if !strings.Contains(string(raw), `"session":"claude-sess-1"`) {
		t.Fatalf("session id missing: %s", raw)
	}
}

func TestReadLinesRecordsRecoveryAgainstArtifact(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	runHook(t, statsBashPayload("make", manyLines(600)), "post-tool")
	evs := statsEvents(t, root)
	if len(evs) != 1 || evs[0].Artifact == "" {
		t.Fatalf("want one decision with an artifact id: %+v", evs)
	}
	art := evs[0].Artifact
	if err := cmdReadLines([]string{art, "--from", "2", "--to", "3"}, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	evs = statsEvents(t, root)
	last := evs[len(evs)-1]
	if last.Kind != "recovery" || last.Artifact != art || last.Lines != 2 {
		t.Fatalf("recovery not recorded correctly: %+v", last)
	}
	s, err := compressstats.Summarize(root, "claude-sess-1")
	if err != nil || s.Recoveries != 1 {
		t.Fatalf("recovery must attribute to its session: %+v %v", s, err)
	}
	_ = filepath.Join
}
