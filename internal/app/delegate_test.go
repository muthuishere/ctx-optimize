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

func TestDelegateStatusUnconfiguredAndNoRunWithoutConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"output_delegation":"on"}`), 0o644) // ships dark
	var out, errb strings.Builder
	if code := Run([]string{"delegate", "status"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "not configured") {
		t.Fatalf("status: %d %q %q", code, out.String(), errb.String())
	}
	tf := filepath.Join(t.TempDir(), "task.md")
	os.WriteFile(tf, []byte("do it"), 0o600)
	out.Reset()
	errb.Reset()
	if code := Run([]string{"delegate", "run", "--task-file", tf}, &out, &errb); code == 0 || !strings.Contains(errb.String(), "not configured") {
		t.Fatalf("run without config must refuse: %d %q", code, errb.String())
	}
}

func TestDelegateRefusesToRecurse(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	t.Setenv(delegateDepthEnv, "1")
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"output_delegation":"on"}`), 0o644)
	modelConfig(t, root, "worker:\n  base_url: http://127.0.0.1:1/v1\n  style: openai\n  model: m\n")
	var out, errb strings.Builder
	if code := Run([]string{"delegate", "run", "--task-file", "x"}, &out, &errb); code == 0 || !strings.Contains(errb.String(), "recurse") {
		t.Fatalf("%d %q", code, errb.String())
	}
}

// The main binary must never link ToolNexus (ADR 41/43): it is the companion's.
func TestMainBinaryDoesNotLinkToolNexus(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not on PATH")
	}
	b, err := exec.Command(gobin, "list", "-deps", "../../cmd/ctx-optimize").CombinedOutput()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	// Exact package paths: internal/delegatehost (host-native routing, ADR 2026-12-05) is allowed in
	// the main binary and shares the prefix; internal/delegate (the worker loop) is not.
	for _, pkg := range strings.Fields(string(b)) {
		if strings.Contains(pkg, "toolnexus") || strings.HasSuffix(pkg, "/internal/delegate") || strings.Contains(pkg, "/internal/delegate/") {
			t.Fatalf("the main binary links ToolNexus or the delegate package: %s", pkg)
		}
	}
}

// End to end with the REAL binaries and a scripted mock endpoint: no real
// model, no spend. Proves config -> credential -> worker loop -> file written,
// that the exec-resolved key reaches the wire but no output, that nothing
// dials when unconfigured, and that the parent's environment is not inherited.
func TestDelegateRunEndToEnd(t *testing.T) {
	if os.Getenv("CTX_OPTIMIZE_TEST_BRIDGE") != "1" {
		t.Skip("set CTX_OPTIMIZE_TEST_BRIDGE=1 to run the delegate end-to-end test")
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
	const secret = "sk-E2E-DELEGATE-SECRET-909090"
	var hits atomic.Int32
	var lastAuth atomic.Value
	lastAuth.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		lastAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"write","arguments":"{\"path\":\"hello.txt\",\"content\":\"hi\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"wrote hello.txt"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer srv.Close()
	helper := filepath.Join(t.TempDir(), "secret.sh")
	os.WriteFile(helper, []byte("#!/bin/sh\nprintf '"+secret+"'\n"), 0o700)
	storeRoot, work := t.TempDir(), t.TempDir()
	task := filepath.Join(t.TempDir(), "task.md")
	os.WriteFile(task, []byte("create hello.txt"), 0o600)
	run := func(args ...string) (string, int) {
		cmd := exec.Command(mainBin, append(args, "--store", storeRoot)...)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "CTX_OPTIMIZE_GLOBAL_ENV="+filepath.Join(storeRoot, "none"), "PARENT_ONLY_VAR=parent-value")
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
	if out, code := run("delegate", "run", "--task-file", task, "--workspace", work); code == 0 || hits.Load() != 0 {
		t.Fatalf("unconfigured must refuse and not dial: %d hits=%d\n%s", code, hits.Load(), out)
	}
	modelConfig(t, storeRoot, fmt.Sprintf("worker:\n  base_url: %s/v1\n  style: openai\n  model: w\n  api_key_exec:\n    command: %s\n    args: [get]\n    name: ANY\n", srv.URL, helper))
	out, code := run("delegate", "run", "--task-file", task, "--workspace", work)
	if code != 0 {
		t.Fatalf("run failed %d\n%s", code, out)
	}
	var st struct {
		State        string   `json:"state"`
		ChangedPaths []string `json:"changed_paths"`
		Session      string   `json:"session"`
	}
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &st); err != nil {
		t.Fatalf("status not JSON: %v\n%s", err, out)
	}
	if st.State != "done" || len(st.ChangedPaths) != 1 || st.ChangedPaths[0] != "hello.txt" {
		t.Fatalf("%+v", st)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "hello.txt")); string(b) != "hi" {
		t.Fatalf("worker did not write the file: %q", b)
	}
	if lastAuth.Load().(string) != "Bearer "+secret {
		t.Fatalf("exec-resolved key did not reach the wire: %q", lastAuth.Load())
	}
	// F3: the companion itself refuses when invoked inside a worker (directly,
	// not through the main binary), even though it clears its environment.
	hitsBefore := hits.Load()
	cmd := exec.Command(filepath.Join(bindir, "ctx-optimize-adapters"), "delegate", "run", "--task-file", task, "--workspace", work, "--store", storeRoot)
	cmd.Env = append(os.Environ(), "CTX_OPTIMIZE_DELEGATE_DEPTH=1", "CTX_OPTIMIZE_GLOBAL_ENV="+filepath.Join(storeRoot, "none"))
	if b, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(b), "recurse") || hits.Load() != hitsBefore {
		t.Fatalf("companion must refuse inside a worker without dialing: err=%v hits %d->%d\n%s", err, hitsBefore, hits.Load(), b)
	}
	// cancel a finished session wipes its transcript
	if out, code := run("delegate", "cancel", st.Session); code != 0 {
		t.Fatalf("cancel: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(storeRoot, "delegate", st.Session+".json")); err == nil {
		t.Fatal("transcript survived cancel")
	}
}

func TestDelegateVerifyCLI(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	mk := func(files map[string]string) string {
		d := t.TempDir()
		for n, c := range files {
			os.WriteFile(filepath.Join(d, n), []byte(c), 0o644)
		}
		return d
	}
	mod := "module fx\n\ngo 1.21\n"
	impl := "package fx\n\nfunc F() int { return 1 }\n"
	tst := "package fx\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {\n\tif F() != 1 {\n\t\tt.Fatal(\"f\")\n\t}\n}\n"
	base := mk(map[string]string{"go.mod": mod, "f.go": impl, "f_test.go": tst})
	good := mk(map[string]string{"go.mod": mod, "f.go": impl, "f_test.go": tst})
	bad := mk(map[string]string{"go.mod": mod, "f.go": "package fx\n\nfunc F() int { return 2 }\n", "f_test.go": "package fx\nimport \"testing\"\nfunc TestF(t *testing.T) {}\n"})
	crit := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(crit, []byte(`{"min_tests":1,"protected":["f_test.go"],"frozen":["go.mod"]}`), 0o644)

	var out, errb strings.Builder
	if code := Run([]string{"delegate", "verify", "--workspace", good, "--baseline", base, "--criteria", crit}, &out, &errb); code != 0 || !strings.Contains(out.String(), `"state":"verified"`) {
		t.Fatalf("good: %d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := Run([]string{"delegate", "verify", "--workspace", bad, "--baseline", base, "--criteria", crit}, &out, &errb); code == 0 || !strings.Contains(out.String(), `"state":"incomplete"`) {
		t.Fatalf("emptied test must be incomplete with a non-zero exit: %d %q", code, out.String())
	}
	out.Reset()
	if code := Run([]string{"delegate", "verify", "--workspace", good, "--baseline", base, "--criteria", filepath.Join(t.TempDir(), "none.json")}, &out, &errb); code == 0 || !strings.Contains(out.String(), `"state":"unknown"`) {
		t.Fatalf("missing criteria must be unknown: %d %q", code, out.String())
	}
	out.Reset()
	if code := Run([]string{"delegate", "snapshot", "--workspace", good}, &out, &errb); code != 0 || len(strings.TrimSpace(out.String())) != 64 {
		t.Fatalf("snapshot: %d %q", code, out.String())
	}
}
