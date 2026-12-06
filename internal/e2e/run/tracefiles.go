package run

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
)

// traceRecorder writes the hook recorder into the run root: it stores the payload on stdin as
// <dir>/<Event>.<random> and prints nothing (a silent hook never changes a host decision).
func traceRecorder(env *host.Env) (string, error) {
	dir := filepath.Join(env.Root, "trace-hooks")
	bin := filepath.Join(env.Root, "trace-bin")
	for _, d := range []string{dir, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	script := "#!/bin/sh\n# ctx-e2e trace recorder: store the hook payload, print nothing\n" +
		"f=$(mktemp \"" + dir + "/$1.XXXXXX\") && cat > \"$f\"\nexit 0\n"
	return dir, os.WriteFile(filepath.Join(bin, "record-hook"), []byte(script), 0o755)
}

// seams for tests (a deny proxy that fails to start; a platform without the sandbox)
var (
	startDeny      = func() (*proxy.Deny, error) { return proxy.StartDeny() }
	sandboxSupport = host.SandboxSupport
)

func portOf(addr string) int {
	_, p, _ := net.SplitHostPort(strings.TrimPrefix(addr, "http://"))
	n, _ := strconv.Atoi(p)
	return n
}

func randomTag() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeTrace writes the JSONL trace, its timeline and its tree.
func writeTrace(dir, scenario, hostName string, t *trace.Trace) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := filepath.Join(dir, scenario+"."+hostName)
	var buf bytes.Buffer
	if err := t.WriteJSONL(&buf); err != nil {
		return "", err
	}
	if err := os.WriteFile(base+".trace.jsonl", buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(base+".timeline.txt", []byte(t.Timeline()), 0o644); err != nil {
		return "", err
	}
	return base + ".trace.jsonl", os.WriteFile(base+".tree.txt", []byte(t.Tree()), 0o644)
}
