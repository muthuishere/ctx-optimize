package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures are redacted payloads captured from Claude Code 2.1.355: the file
// name says where the call came from.
func TestToolCallOriginOnCapturedPayloads(t *testing.T) {
	files, _ := filepath.Glob("testdata/hook_origin/claude-*.json")
	if len(files) < 10 {
		t.Fatalf("fixtures missing: %d", len(files))
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		want := originDirect
		if strings.HasPrefix(filepath.Base(f), "claude-script-") {
			want = originScript
		}
		if got := toolCallOrigin("claude", raw); got != want {
			t.Errorf("%s: origin %q, want %q", f, got, want)
		}
	}
}

func TestToolCallOriginHostsWithoutScripts(t *testing.T) {
	for _, host := range []string{"opencode", "devin"} {
		if got := toolCallOrigin(host, []byte(`{}`)); got != originDirect {
			t.Errorf("%s: origin %q, want direct", host, got)
		}
	}
}

func TestToolCallOriginUnknown(t *testing.T) {
	for _, c := range []struct{ host, payload string }{
		{"claude", `{}`}, {"claude", `not json`}, {"claude", `{"tool_use_id":"call_1"}`},
		{"karya", `{"tool_use_id":"repl_1"}`}, {"", `{"tool_use_id":"toolu_1"}`},
	} {
		if got := toolCallOrigin(c.host, []byte(c.payload)); got != originUnknown {
			t.Errorf("%s %s: origin %q, want unknown", c.host, c.payload, got)
		}
	}
}
