//go:build !windows

package app

import (
	"syscall"
	"testing"
	"time"
)

// ADR 54 s8: a small result passes with about 10 ms of hook CPU. CPU time, not
// wall time, so a loaded machine cannot flake it; the bound is a ceiling on
// what the in-process work may cost per call.
func TestSmallResultPassThroughCPUPin(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	payloads := []string{
		statsBashPayload("ls", "a\nb\n"),
		toolPayload("Read", map[string]any{"file_path": "/x"}, map[string]any{"type": "text", "file": map[string]any{"filePath": "/x", "content": "tiny"}}, nil),
		toolPayload("mcp__s__t", map[string]any{}, "small", nil),
		toolPayload("grep", map[string]any{}, map[string]any{"success": true, "output": "x", "error": nil}, nil),
	}
	cpu := func() time.Duration {
		var r syscall.Rusage
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &r)
		return time.Duration(r.Utime.Nano() + r.Stime.Nano())
	}
	runHook(t, payloads[0], "post-tool") // warm: regexps, config
	const rounds = 100
	before := cpu()
	for i := 0; i < rounds; i++ {
		for _, p := range payloads {
			runHook(t, p, "post-tool")
		}
	}
	per := (cpu() - before) / (rounds * time.Duration(len(payloads)))
	t.Logf("small pass-through: %v CPU per call", per)
	if per > 2*time.Millisecond { // measured ~0.15 ms; the ADR budget is 10 ms for the whole call incl. process start
		t.Fatalf("small pass-through costs %v in-process CPU per call, ceiling 2ms", per)
	}
}
