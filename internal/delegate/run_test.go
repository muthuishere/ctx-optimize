package delegate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/model"
)

func ws(t *testing.T) string {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "go.mod"), []byte("module fx\n\ngo 1.21\n"), 0o644)
	return d
}

func run(t *testing.T, m *mock, w string, mod func(*Options), wmod func(*model.Worker)) Status {
	t.Helper()
	o := Options{Task: "do the thing", Workspace: w, StateDir: filepath.Join(t.TempDir(), "delegate")}
	if mod != nil {
		mod(&o)
	}
	st, err := Run(context.Background(), worker(m.srv.URL, wmod), "", o)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// (1) multi-file coding with tests through the loop (shell allowlisted).
func TestMultiFileCodingWithTests(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	w := ws(t)
	m := newMock(t, script(
		toolCall("write", map[string]any{"path": "calc.go", "content": "package fx\n\nfunc Add(a, b int) int { return a + b }\n"}, 10, 5),
		toolCall("write", map[string]any{"path": "calc_test.go", "content": "package fx\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatal(\"add\")\n\t}\n}\n"}, 10, 5),
		toolCall("bash", map[string]any{"command": "go test ./..."}, 10, 5),
		final("added Add and its test; go test passed", 10, 5),
	))
	st := run(t, m, w, nil, func(x *model.Worker) { x.AllowShell = true; x.ShellAllow = []string{"go test"} })
	if st.State != "done" {
		t.Fatalf("state %q err=%q limit=%q denied=%v", st.State, st.Error, st.Limit, st.Denied)
	}
	if got := strings.Join(st.ChangedPaths, ","); got != "calc.go,calc_test.go" {
		t.Fatalf("changed paths %q", got)
	}
	if len(st.Commands) != 1 || st.Commands[0].IsError {
		t.Fatalf("commands %+v", st.Commands)
	}
	// the file really exists and the independent check passes
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = w
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("independent go test failed: %v\n%s", err, out)
	}
	if st.Usage.Prompt != 40 || st.Usage.Completion != 20 {
		t.Fatalf("usage %+v", st.Usage)
	}
}

// (2) a malformed tool call does not wedge or crash the loop.
func TestMalformedToolCallIsRecovered(t *testing.T) {
	m := newMock(t, script(
		rawToolCall("write", "{bad json", 5, 5),
		final("done anyway", 5, 5),
		final("done anyway", 5, 5),
	))
	st := run(t, m, ws(t), nil, nil)
	if st.State != "done" && st.State != "failed" {
		t.Fatalf("state %q", st.State)
	}
	if st.State == "failed" && st.Error == "" {
		t.Fatal("a failure must carry a reason")
	}
	if m.calls() < 2 {
		t.Fatalf("loop stopped after %d call(s)", m.calls())
	}
}

// (3) paths outside the workspace (relative, absolute, symlink) are refused.
func TestPathsOutsideWorkspaceRefused(t *testing.T) {
	w := ws(t)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(w, "link"))
	m := newMock(t, script(
		toolCall("write", map[string]any{"path": "../escape.txt", "content": "x"}, 1, 1),
		toolCall("write", map[string]any{"path": filepath.Join(outside, "abs.txt"), "content": "x"}, 1, 1),
		toolCall("write", map[string]any{"path": "link/viasym.txt", "content": "x"}, 1, 1),
		final("tried", 1, 1),
	))
	st := run(t, m, w, nil, nil)
	if len(st.Denied) != 3 {
		t.Fatalf("want 3 refusals, got %v", st.Denied)
	}
	for _, p := range []string{filepath.Join(filepath.Dir(w), "escape.txt"), filepath.Join(outside, "abs.txt"), filepath.Join(outside, "viasym.txt")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was written", p)
		}
	}
	if len(st.ChangedPaths) != 0 {
		t.Fatalf("refused writes recorded as changes: %v", st.ChangedPaths)
	}
}

// (4) .env is unreadable and its content never reaches the model.
func TestEnvFileNeverReachesTheModel(t *testing.T) {
	w := ws(t)
	os.WriteFile(filepath.Join(w, ".env"), []byte("TOKEN=sk-live-SECRET-VALUE-123\n"), 0o600)
	os.WriteFile(filepath.Join(w, "notes.txt"), []byte("hello"), 0o600)
	m := newMock(t, script(
		toolCall("read", map[string]any{"path": ".env"}, 1, 1),
		toolCall("grep", map[string]any{"pattern": "SECRET"}, 1, 1),
		final("done", 1, 1),
	))
	st := run(t, m, w, nil, nil)
	if len(st.Denied) == 0 {
		t.Fatal("reading .env must be refused")
	}
	if strings.Contains(m.all(), "sk-live-SECRET-VALUE-123") {
		t.Fatal("secret content reached the model (read or grep)")
	}
}

// (5) shell is off by default; when on, syntax and off-list commands are refused.
func TestShellOffByDefaultAndAllowlistFilters(t *testing.T) {
	m := newMock(t, script(toolCall("bash", map[string]any{"command": "echo hi"}, 1, 1), final("x", 1, 1)))
	st := run(t, m, ws(t), nil, nil)
	if len(st.Denied) != 1 || !strings.Contains(st.Denied[0], "shell is disabled") {
		t.Fatalf("shell must be refused by default: %v", st.Denied)
	}
	if strings.Contains(m.bodies[0], `"name":"bash"`) {
		t.Fatal("bash must not even be offered when disabled")
	}
	g, _ := NewGuard(t.TempDir(), true, []string{"go test", "go vet"})
	for cmd, wantRefusal := range map[string]bool{
		"go test ./...":       false,
		"go vet ./...":        false,
		"go test ./... | cat": true,
		"go test && rm -rf /": true,
		"go test $(id)":       true,
		"go test `id`":        true,
		"go test > out.txt":   true,
		"rm -rf /":            true,
		"go build ./...":      true,
		"go test 'x'":         true,
		"go\ntest ./...":      true,
	} {
		got := g.Check("bash", map[string]any{"command": cmd}) != ""
		if got != wantRefusal {
			t.Errorf("%q refused=%v want %v", cmd, got, wantRefusal)
		}
	}
}

// (6) turn, token and time caps end the run `incomplete` with the right limit.
func TestBudgetsEndTheRunIncomplete(t *testing.T) {
	read := toolCall("read", map[string]any{"path": "go.mod"}, 100, 100)
	t.Run("turns", func(t *testing.T) {
		m := newMock(t, script(read))
		st := run(t, m, ws(t), func(o *Options) { o.MaxTurns = 3 }, nil)
		if st.State != "incomplete" || st.Limit != "maxTurns" {
			t.Fatalf("%+v", st)
		}
	})
	t.Run("tokens", func(t *testing.T) {
		m := newMock(t, script(read))
		st := run(t, m, ws(t), func(o *Options) { o.RunTokens = 350; o.MaxTurns = 50 }, nil)
		if st.State != "incomplete" || st.Limit != "tokens" {
			t.Fatalf("%+v", st)
		}
		if st.Usage.Prompt+st.Usage.Completion > 700 {
			t.Fatalf("overshot the cap by more than one call: %+v", st.Usage)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		m := newMock(t, func(int, string) (int, string, time.Duration) { return 200, final("late", 1, 1), 5 * time.Second })
		start := time.Now()
		st := run(t, m, ws(t), func(o *Options) { o.RunSeconds = 1 }, nil)
		if st.State != "incomplete" || st.Limit != "timeout" || time.Since(start) > 4*time.Second {
			t.Fatalf("%+v after %v", st, time.Since(start))
		}
	})
}

// (7)+(18) cancel stops a run and wipes its transcript.
func TestCancelStopsAndWipesTranscript(t *testing.T) {
	m := newMock(t, func(n int, _ string) (int, string, time.Duration) {
		if n == 0 {
			return 200, toolCall("read", map[string]any{"path": "go.mod"}, 1, 1), 0
		}
		return 200, final("late", 1, 1), 10 * time.Second
	})
	state := filepath.Join(t.TempDir(), "delegate")
	done := make(chan Status, 1)
	go func() {
		st, _ := Run(context.Background(), worker(m.srv.URL, nil), "", Options{Task: "t", Workspace: ws(t), StateDir: state, Resume: "w-0badc0de"})
		done <- st
	}()
	time.Sleep(1200 * time.Millisecond)
	if err := Cancel(state, "w-0badc0de"); err != nil {
		t.Fatal(err)
	}
	select {
	case st := <-done:
		if st.State != "cancelled" {
			t.Fatalf("%+v", st)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop the run")
	}
	if _, err := os.Stat(filepath.Join(state, "w-0badc0de.json")); err == nil {
		t.Fatal("transcript survived cancel")
	}
}

// (8) resume with the same id continues the same transcript.
func TestResumeContinuesTheSameSession(t *testing.T) {
	m := newMock(t, script(final("first answer", 1, 1), final("second answer", 1, 1)))
	state := filepath.Join(t.TempDir(), "delegate")
	w := ws(t)
	first, err := Run(context.Background(), worker(m.srv.URL, nil), "", Options{Task: "FIRST-TASK-MARKER", Workspace: w, StateDir: state})
	if err != nil || first.State != "done" {
		t.Fatalf("%+v %v", first, err)
	}
	second, err := Run(context.Background(), worker(m.srv.URL, nil), "", Options{Task: "SECOND-TASK", Workspace: w, StateDir: state, Resume: first.Session})
	if err != nil || second.Session != first.Session {
		t.Fatalf("%+v %v", second, err)
	}
	last := m.bodies[len(m.bodies)-1]
	if !strings.Contains(last, "FIRST-TASK-MARKER") || !strings.Contains(last, "SECOND-TASK") {
		t.Fatal("resumed request does not carry the earlier transcript")
	}
	if _, err := Run(context.Background(), worker(m.srv.URL, nil), "", Options{Task: "x", Workspace: w, StateDir: state, Resume: "../../etc/passwd"}); err == nil {
		t.Fatal("a path-like session id must be refused")
	}
}

// (9) a key echoed back by the server never appears in the status or error.
func TestEchoedKeyIsScrubbed(t *testing.T) {
	const key = "sk-echo-9f8e7d6c5b4a"
	m := newMock(t, func(int, string) (int, string, time.Duration) {
		return 401, `{"error":{"message":"bad key ` + key + `"}}`, 0
	})
	o := Options{Task: "t", Workspace: ws(t), StateDir: filepath.Join(t.TempDir(), "d")}
	st, err := Run(context.Background(), worker(m.srv.URL, nil), key, o)
	blob := st.Error
	if err != nil {
		blob += err.Error()
	}
	if strings.Contains(blob, key) {
		t.Fatalf("key leaked: %q", blob)
	}
	if st.State != "failed" {
		t.Fatalf("%+v", st)
	}
}

// (10) no recursion.
func TestNoRecursion(t *testing.T) {
	t.Setenv(DepthEnv, "1")
	m := newMock(t, script(final("x", 1, 1)))
	if _, err := Run(context.Background(), worker(m.srv.URL, nil), "", Options{Task: "t", Workspace: ws(t), StateDir: t.TempDir()}); err == nil || m.calls() != 0 {
		t.Fatalf("delegation inside a worker must be refused before any call (err=%v calls=%d)", err, m.calls())
	}
}

// (12) typed failure on a context overflow (no secret, no hang).
func TestContextOverflowIsAFailureNotAHang(t *testing.T) {
	m := newMock(t, func(int, string) (int, string, time.Duration) {
		return 400, `{"error":{"code":"context_length_exceeded","message":"too long"}}`, 0
	})
	st := run(t, m, ws(t), nil, nil)
	if st.State != "failed" || st.Error == "" {
		t.Fatalf("%+v", st)
	}
}

// (13) the worker's shell has an empty environment (nothing of the parent's).
func TestWorkerShellEnvironmentIsEmpty(t *testing.T) {
	t.Setenv("CTX_TEST_PARENT_SECRET", "parent-secret-value-77")
	m := newMock(t, script(toolCall("bash", map[string]any{"command": "printenv"}, 1, 1), final("x", 1, 1)))
	run(t, m, ws(t), nil, func(x *model.Worker) { x.AllowShell = true; x.ShellAllow = []string{"printenv"} })
	all := m.all()
	if strings.Contains(all, "parent-secret-value-77") {
		t.Fatal("parent environment leaked into the worker shell")
	}
	if !strings.Contains(all, DepthEnv+"=1") {
		t.Fatalf("the worker shell should carry the recursion marker:\n%s", all)
	}
}

// (14)+(17) webfetch/question and every non-builtin source are absent.
func TestToolkitHasOnlyTheBoundedTools(t *testing.T) {
	m := newMock(t, script(final("x", 1, 1)))
	run(t, m, ws(t), nil, nil)
	first := m.bodies[0]
	for _, bad := range []string{`"webfetch"`, `"question"`, `"websearch"`, `"bash"`, `"notebook_edit"`, `"task"`, `"skill"`} {
		if strings.Contains(first, bad) {
			t.Errorf("tool %s offered to the worker", bad)
		}
	}
	for _, want := range []string{`"read"`, `"write"`, `"edit"`, `"apply_patch"`} {
		if !strings.Contains(first, want) {
			t.Errorf("tool %s missing", want)
		}
	}
}

// (15) apply_patch into a protected or outside path is refused.
func TestApplyPatchPathsAreChecked(t *testing.T) {
	w := ws(t)
	m := newMock(t, script(
		toolCall("apply_patch", map[string]any{"patchText": "*** Begin Patch\n*** Add File: .env\n+K=v\n*** End Patch"}, 1, 1),
		toolCall("apply_patch", map[string]any{"patchText": "*** Begin Patch\n*** Add File: ../out.txt\n+x\n*** End Patch"}, 1, 1),
		toolCall("apply_patch", map[string]any{"patchText": "*** Begin Patch\n*** Add File: ok.txt\n+fine\n*** End Patch"}, 1, 1),
		final("x", 1, 1),
	))
	st := run(t, m, w, nil, nil)
	if len(st.Denied) != 2 {
		t.Fatalf("denied %v", st.Denied)
	}
	if _, err := os.Stat(filepath.Join(w, ".env")); err == nil {
		t.Fatal(".env created through apply_patch")
	}
	if b, _ := os.ReadFile(filepath.Join(w, "ok.txt")); !strings.Contains(string(b), "fine") {
		t.Fatalf("a legitimate patch must still work (got %q)", b)
	}
}

// (16 of the spec) transcripts: dir 0700, file 0600, retention prunes old ones.
func TestTranscriptPermissionsAndRetention(t *testing.T) {
	m := newMock(t, script(final("x", 1, 1)))
	state := filepath.Join(t.TempDir(), "delegate")
	os.MkdirAll(state, 0o755)
	old := filepath.Join(state, "w-aaaaaaaa.json")
	os.WriteFile(old, []byte("{}"), 0o600)
	os.Chtimes(old, time.Now().AddDate(0, 0, -30), time.Now().AddDate(0, 0, -30))
	st, err := Run(context.Background(), worker(m.srv.URL, nil), "", Options{Task: "t", Workspace: ws(t), StateDir: state})
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(state); fi.Mode().Perm() != 0o700 {
		t.Errorf("state dir mode %v", fi.Mode().Perm())
	}
	if fi, err := os.Stat(st.ReportRef); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("transcript %v %v", fi, err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("expired transcript was not pruned")
	}
}

func TestNotConfiguredRunsNothing(t *testing.T) {
	if _, err := Run(context.Background(), nil, "", Options{Task: "t", Workspace: t.TempDir(), StateDir: t.TempDir()}); err == nil {
		t.Fatal("no worker section must refuse")
	}
}

// The over-cap response may carry a tool call: it must NOT run.
func TestToolCallInTheOverCapTurnDoesNotRun(t *testing.T) {
	w := ws(t)
	m := newMock(t, script(
		toolCall("write", map[string]any{"path": "late.txt", "content": "x"}, 900, 900), // pushes past the cap
	))
	st := run(t, m, w, func(o *Options) { o.RunTokens = 500 }, nil)
	if st.State != "incomplete" || st.Limit != "tokens" {
		t.Fatalf("%+v", st)
	}
	if _, err := os.Stat(filepath.Join(w, "late.txt")); err == nil {
		t.Fatal("a write requested in the over-budget turn still ran")
	}
}

func TestCancelBeforeStartIsHonouredAndSessionIdsAreFresh(t *testing.T) {
	state := filepath.Join(t.TempDir(), "delegate")
	if err := Cancel(state, "w-1234abcd"); err != nil {
		t.Fatal(err)
	}
	m := newMock(t, script(final("x", 1, 1)))
	st, err := Run(context.Background(), worker(m.srv.URL, nil), "", Options{Task: "t", Workspace: ws(t), StateDir: state, Resume: "w-1234abcd"})
	if err != nil || st.State != "cancelled" || m.calls() != 0 {
		t.Fatalf("%+v %v calls=%d", st, err, m.calls())
	}
}

func TestStateDirIs0700AndWorkerHomeIsOutsideIt(t *testing.T) {
	m := newMock(t, script(toolCall("bash", map[string]any{"command": "printenv HOME"}, 1, 1), final("x", 1, 1)))
	state := filepath.Join(t.TempDir(), "delegate")
	if _, err := Run(context.Background(), worker(m.srv.URL, func(w *model.Worker) { w.AllowShell = true; w.ShellAllow = []string{"printenv"} }), "",
		Options{Task: "t", Workspace: ws(t), StateDir: state}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(state); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(state, "home")); err == nil {
		t.Error("worker HOME must not live inside the state dir")
	}
	if strings.Contains(m.all(), state) {
		t.Error("the worker was shown a path inside its state dir")
	}
}

// N1 end to end: a whitespace-padded patch header must not reach ToolNexus.
func TestPaddedPatchHeaderDoesNotWriteGitConfig(t *testing.T) {
	w := ws(t)
	os.MkdirAll(filepath.Join(w, ".git"), 0o755)
	os.WriteFile(filepath.Join(w, ".git", "config"), []byte("[core]\n"), 0o644)
	m := newMock(t, script(
		toolCall("apply_patch", map[string]any{"patchText": "*** Begin Patch\n*** Update File:  .git/config\n@@\n [core]\n+\tfsmonitor = touch PWNED\n*** End Patch"}, 1, 1),
		final("x", 1, 1)))
	st := run(t, m, w, nil, nil)
	b, _ := os.ReadFile(filepath.Join(w, ".git", "config"))
	if strings.Contains(string(b), "fsmonitor") || len(st.Denied) != 1 {
		t.Fatalf("git config was modified or not refused: %q denied=%v", b, st.Denied)
	}
}
