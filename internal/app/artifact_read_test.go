package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/compressstats"
)

// Reading a saved original back costs what it saved: compress 92 KB, then cat
// or Read the artifact, and the net is about zero or below, never twice.
func TestArtifactReadIsSubtracted(t *testing.T) {
	big := strings.Repeat(strings.Repeat("x", 63)+"\n", 1475) // 92 KB
	bash := func(cmd, out string) func(map[string]any) {
		return func(p map[string]any) {
			p["tool_input"] = map[string]any{"command": cmd}
			p["tool_response"].(map[string]any)["stdout"] = out
		}
	}
	for _, c := range []struct {
		name string
		back func(t *testing.T, art string)
	}{
		{"cat", func(t *testing.T, art string) {
			runHook(t, fixturePayload(t, "claude-direct-bash-post", bash("cat "+art, big)), "post-tool")
		}},
		{"Read", func(t *testing.T, art string) {
			runHook(t, fixturePayload(t, "claude-direct-read-post", func(p map[string]any) {
				p["tool_input"] = map[string]any{"file_path": art}
				p["tool_response"] = map[string]any{"type": "text", "file": map[string]any{"filePath": art, "content": big}}
			}), "post-tool")
		}},
		{"read-lines through the shell", func(t *testing.T, art string) {
			// the CLI writes the recovery row; the hook's row for the same call must not count again
			if err := cmdReadLines([]string{art, "--from", "1", "--to", "1475"}, &strings.Builder{}); err != nil {
				t.Fatal(err)
			}
			runHook(t, fixturePayload(t, "claude-direct-bash-post", bash("ctx-optimize read-lines "+art+" --from 1 --to 1475", big)), "post-tool")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("CTX_OPTIMIZE_STORE", root)
			t.Setenv("CLAUDE_CODE_SESSION_ID", "")
			out := runHook(t, fixturePayload(t, "claude-direct-bash-post", bash("make logs", big)), "post-tool")
			m := regexp.MustCompile(`Original: ([^\s"\\]+)`).FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("not compressed: %.200q", out)
			}
			c.back(t, m[1])
			s, err := compressstats.Summarize(root, "")
			if err != nil {
				t.Fatal(err)
			}
			if s.BytesGross < 80_000 || s.BytesSaved > 0 || s.BytesSaved < -int(len(big))/5 || s.Recoveries != 1 {
				t.Fatalf("gross %d, read back %d, net %d, recoveries %d", s.BytesGross, s.BytesReadBack, s.BytesSaved, s.Recoveries)
			}
		})
	}
}

// Switched off, a script's result is logged "disabled", not "script-internal".
func TestScriptCallWithCompressionOffIsDisabled(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	seedAllOn(root) // audit on
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"off","compress_audit":"on"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runHookDefault(t, fixturePayload(t, "claude-script-bash-post", func(map[string]any) {}), "post-tool")
	ev := statsEvents(t, root)
	if len(ev) != 1 || ev[0].Reason != "disabled" {
		t.Fatalf("want one disabled row, got %+v", ev)
	}
}

// An image row says who made the call, and only marked rows enter the estimate.
func TestImageRowsCarryOrigin(t *testing.T) {
	for _, c := range []struct{ fixture, want string }{
		{"claude-script-read-pre", "script"},
		{"claude-direct-read-pre", "direct"},
	} {
		root, dir := t.TempDir(), t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", root)
		png := bigPNG(t, dir, "big.png", 2400, 1600)
		runHook(t, fixturePayload(t, c.fixture, func(p map[string]any) {
			p["cwd"], p["tool_input"] = dir, map[string]any{"file_path": png}
		}), "pre-tool")
		ev := statsEvents(t, root)
		if len(ev) != 1 || ev[0].Kind != "image" || ev[0].Origin != c.want {
			t.Errorf("%s: want one %s image row, got %+v", c.fixture, c.want, ev)
		}
	}
}
