package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func modelConfig(t *testing.T, storeRoot, yaml string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(storeRoot, "config.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestModelStatusUnconfigured(t *testing.T) {
	storeRoot := t.TempDir()
	out, code := runCLIIn(t, storeRoot, "model", "status")
	if code != 0 || !strings.Contains(out, "decision: not configured") || !strings.Contains(out, "completion: not configured") {
		t.Fatalf("code %d:\n%s", code, out)
	}
	// Unconfigured `test` is a clear error and calls nothing.
	for _, which := range []string{"decision", "completion"} {
		out, code := runCLIIn(t, storeRoot, "model", "test", which)
		if code == 0 || !strings.Contains(out, "not configured") || !strings.Contains(out, "nothing was called") {
			t.Fatalf("%s: code %d:\n%s", which, code, out)
		}
	}
}

func TestModelStatusRedactsAndIsIndependent(t *testing.T) {
	storeRoot := t.TempDir()
	t.Setenv("CTXOPT_APP_KEY", "sk-APP-VALUE-MUST-NOT-PRINT")
	modelConfig(t, storeRoot, "completion:\n  base_url: https://llm.example.test/v1\n  style: anthropic\n  model: m\n  api_key_env: CTXOPT_APP_KEY\n")
	out, code := runCLIIn(t, storeRoot, "model", "status")
	if code != 0 || strings.Contains(out, "sk-APP-VALUE") ||
		!strings.Contains(out, "decision: not configured") ||
		!strings.Contains(out, "completion: configured") || !strings.Contains(out, "env CTXOPT_APP_KEY") {
		t.Fatalf("code %d:\n%s", code, out)
	}
}

// A malformed model config fails `model` with a clear error and has ZERO
// effect on every deterministic verb.
func TestMalformedModelConfigDoesNotTouchGraphVerbs(t *testing.T) {
	repo := t.TempDir()
	storeRoot := t.TempDir()
	writeRepoAt(t, repo, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	if out, code := runCLIIn(t, storeRoot, "add", repo); code != 0 {
		t.Fatalf("add: %s", out)
	}
	before, _ := runCLIIn(t, storeRoot, "card", "Alpha", "--path", repo)
	modelConfig(t, storeRoot, "decision: [unclosed")
	out, code := runCLIIn(t, storeRoot, "model", "status")
	if code == 0 || !strings.Contains(out, "config.yaml") {
		t.Fatalf("model status must fail naming the file: %d %s", code, out)
	}
	for _, args := range [][]string{{"card", "Alpha"}, {"query", "Alpha"}, {"status"}, {"config"}} {
		out, code := runCLIIn(t, storeRoot, append(args, "--path", repo)...)
		if code != 0 {
			t.Fatalf("%v broke under a bad model config: %d %s", args, code, out)
		}
	}
	after, _ := runCLIIn(t, storeRoot, "card", "Alpha", "--path", repo)
	if before != after {
		t.Fatal("card output changed under a bad model config")
	}
}

// End to end with the REAL binaries (the main binary execs the companion):
// env-gated like the capture bridge test. Proves, against an httptest mock,
// that decision and completion work independently, that an exec-resolved
// credential reaches the wire, and that the secret appears in no captured
// stdout or stderr, and that nothing dials when unconfigured.
func TestModelTestEndToEnd(t *testing.T) {
	if os.Getenv("CTX_OPTIMIZE_TEST_BRIDGE") != "1" {
		t.Skip("set CTX_OPTIMIZE_TEST_BRIDGE=1 to run the model end-to-end test")
	}
	if runtime.GOOS == "windows" {
		t.Skip("posix helper script")
	}
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	bindir := t.TempDir()
	mainBin := filepath.Join(bindir, "ctx-optimize")
	for target, out := range map[string]string{
		"../../cmd/ctx-optimize":          mainBin,
		"../../cmd/ctx-optimize-adapters": filepath.Join(bindir, "ctx-optimize-adapters"),
	} {
		if b, err := exec.Command(gobin, "build", "-o", out, target).CombinedOutput(); err != nil {
			t.Fatalf("go build %s: %v\n%s", target, err, b)
		}
	}

	const secret = "sk-E2E-EXEC-SECRET-424242"
	var hits atomic.Int32
	var lastAuth atomic.Value
	lastAuth.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lastAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/systemone"):
			var req struct {
				Questions map[string]any `json:"questions"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			ans := map[string]any{}
			for k := range req.Questions {
				ans[k] = map[string]any{"type": "noul", "noul": 0.9}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"model": "mock", "answers": ans})
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			fmt.Fprint(w, `{"model":"mock","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		}
	}))
	defer srv.Close()

	helper := filepath.Join(t.TempDir(), "secret.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf '"+secret+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	storeRoot := t.TempDir()
	run := func(args ...string) (string, int) {
		cmd := exec.Command(mainBin, append(args, "--store", storeRoot)...)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "CTX_OPTIMIZE_GLOBAL_ENV="+filepath.Join(storeRoot, "none"))
		b, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("secret leaked into output of %v:\n%s", args, b)
		}
		return string(b), code
	}

	// Unconfigured: nothing dials.
	if out, code := run("model", "test", "decision"); code == 0 || hits.Load() != 0 {
		t.Fatalf("unconfigured: code %d hits %d\n%s", code, hits.Load(), out)
	}

	// Decision only.
	modelConfig(t, storeRoot, fmt.Sprintf("decision:\n  base_url: %s/v1\n  model: d\n  api_key_exec:\n    command: %s\n    args: [get]\n    name: ANY_NAME\n", srv.URL, helper))
	out, code := run("model", "test", "decision")
	if code != 0 || !strings.Contains(out, "decision ok") || lastAuth.Load().(string) != "Bearer "+secret {
		t.Fatalf("decision: code %d auth %q\n%s", code, lastAuth.Load(), out)
	}
	if out, code := run("model", "test", "completion"); code == 0 || !strings.Contains(out, "not configured") {
		t.Fatalf("completion must stay unconfigured: %d\n%s", code, out)
	}

	// Completion too.
	modelConfig(t, storeRoot, fmt.Sprintf("decision:\n  base_url: %[1]s/v1\n  model: d\ncompletion:\n  base_url: %[1]s/v1\n  style: openai\n  model: c\n  api_key_exec:\n    command: %[2]s\n    name: ANY_NAME\n", srv.URL, helper))
	if out, code := run("model", "test", "completion"); code != 0 || !strings.Contains(out, "completion ok") {
		t.Fatalf("completion: code %d\n%s", code, out)
	}

	// Unreachable endpoint: clear error, exit non-zero, no secret.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	modelConfig(t, storeRoot, fmt.Sprintf("completion:\n  base_url: %s/v1\n  style: openai\n  model: c\n  timeout_seconds: 2\n  api_key_exec:\n    command: %s\n    name: N\n", deadURL, helper))
	if out, code := run("model", "test", "completion"); code == 0 || out == "" {
		t.Fatalf("dead endpoint: code %d\n%s", code, out)
	}
}
