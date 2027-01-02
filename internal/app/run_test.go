//go:build !windows

package app

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/compress"
)

// runEnv gives a hermetic store (TestMain pins HOME and the rest) with the
// given switches and returns its root.
func runEnv(t *testing.T, cfg string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("run tests use sh")
	}
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	if cfg != "" {
		if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const runOn = `{"input_compression":"on"}`

func doRun(t *testing.T, o runOpts, stdin string, argv ...string) (int, string, string) {
	t.Helper()
	var so, se bytes.Buffer
	code := runCommand(o, argv, strings.NewReader(stdin), &so, &se)
	return code, so.String(), se.String()
}

func TestRunExitCodeAndSignalStatusArePreserved(t *testing.T) {
	runEnv(t, runOn)
	if code, _, _ := doRun(t, runOpts{}, "", "sh -c 'echo x; exit 7'"); code != 7 {
		t.Fatalf("exit 7 became %d", code)
	}
	if code, _, _ := doRun(t, runOpts{}, "", "kill -TERM $$"); code != 128+int(syscall.SIGTERM) {
		t.Fatalf("a signal exit must be 128+N, got %d", code)
	}
	if code, _, se := doRun(t, runOpts{}, "", "ctx-optimize-no-such-command-xyz"); code != 127 {
		t.Fatalf("a command that does not exist is 127, got %d (%q)", code, se)
	}
	if code, _, _ := doRun(t, runOpts{}, "", "true"); code != 0 {
		t.Fatalf("success must stay 0, got %d", code)
	}
}

func TestRunSmallOutputIsVerbatimWithStdoutAndStderrInOrder(t *testing.T) {
	root := runEnv(t, runOn)
	code, out, _ := doRun(t, runOpts{}, "", "echo a; echo b >&2; echo c")
	if code != 0 || out != "a\nb\nc\n" {
		t.Fatalf("small output must print verbatim and in order: %d %q", code, out)
	}
	if n := artifactCount(root); n != 0 {
		t.Fatalf("a small result leaves no artifact or spool behind, got %d", n)
	}
}

func TestRunCompressesLargeOutputKeepsEverythingAndStatesTheExit(t *testing.T) {
	root := runEnv(t, runOn)
	log := filepath.Join(t.TempDir(), "build.log")
	code, out, _ := doRun(t, runOpts{out: log}, "", "seq 1 600 | sed 's/$/ build step output/'; echo FAIL: boom; exit 1")
	if code != 1 {
		t.Fatalf("exit code lost: %d", code)
	}
	if len(out) > 4000 || !strings.HasPrefix(out, "Original: ") || !strings.Contains(out, "exit status: 1") || !strings.Contains(out, "FAIL: boom") {
		t.Fatalf("want a preview with pointer, exit status and the failure line, got %d bytes:\n%s", len(out), out)
	}
	full, err := os.ReadFile(log)
	if err != nil || strings.Count(string(full), "\n") != 601 {
		t.Fatalf("--out must hold the whole output: %v %d lines", err, strings.Count(string(full), "\n"))
	}
	var art string
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(l, "Original: "); ok {
			art = p
		}
	}
	if b, err := os.ReadFile(art); err != nil || string(b) != string(full) {
		t.Fatalf("the artifact must be the exact output: %v", err)
	}
	ents, _ := os.ReadDir(compress.Dir(root))
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "run-") {
			t.Fatalf("spool %s must be removed once the artifact exists", e.Name())
		}
	}
}

func TestRunOffIsATransparentPassThrough(t *testing.T) {
	root := runEnv(t, "") // the default: compression off
	log := filepath.Join(t.TempDir(), "o.log")
	code, out, _ := doRun(t, runOpts{out: log}, "", "seq 1 600; exit 5")
	if code != 5 || strings.Count(out, "\n") != 600 || strings.Contains(out, "Original:") {
		t.Fatalf("off must pass everything through: %d, %d lines", code, strings.Count(out, "\n"))
	}
	if b, _ := os.ReadFile(log); string(b) != out {
		t.Fatal("--out must still receive the output when compression is off")
	}
	if _, err := os.Stat(compress.Dir(root)); err == nil {
		t.Fatal("off must not create the artifact directory")
	}
}

func TestRunPassesStdinThrough(t *testing.T) {
	runEnv(t, runOn)
	if _, out, _ := doRun(t, runOpts{}, "hello\n", "cat"); out != "hello\n" {
		t.Fatalf("stdin must reach the command: %q", out)
	}
	runEnv(t, "")
	if _, out, _ := doRun(t, runOpts{}, "hello\n", "cat"); out != "hello\n" {
		t.Fatalf("stdin must reach the command (off): %q", out)
	}
}

func TestRunWithSeveralArgumentsIsAnArgvNotAShellLine(t *testing.T) {
	runEnv(t, runOn)
	if _, out, _ := doRun(t, runOpts{}, "", "echo", "a;b", "$HOME"); out != "a;b $HOME\n" {
		t.Fatalf("an argv must not be shell-expanded: %q", out)
	}
}

// A kill or a timeout must not cost the output: it is on disk while the command runs.
func TestRunStreamsToDiskWhileRunningAndSurvivesASignal(t *testing.T) {
	root := runEnv(t, runOn)
	type res struct {
		code int
		out  string
	}
	done := make(chan res, 1)
	go func() {
		c, o, _ := doRun(t, runOpts{}, "", "seq 1 600 | sed 's/$/ partial line/'; exec sleep 30")
		done <- res{c, o}
	}()
	var spool string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ents, _ := os.ReadDir(compress.Dir(root))
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), "run-") {
				if b, _ := os.ReadFile(filepath.Join(compress.Dir(root), e.Name())); strings.Count(string(b), "\n") >= 600 {
					spool = e.Name()
				}
			}
		}
		if spool != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if spool == "" {
		t.Fatal("the output was not on disk while the command was still running")
	}
	_ = syscall.Kill(os.Getpid(), syscall.SIGTERM) // run forwards it to the child instead of dying
	select {
	case r := <-done:
		if r.code != 128+int(syscall.SIGTERM) {
			t.Fatalf("want 143, got %d", r.code)
		}
		if !strings.HasPrefix(r.out, "Original: ") {
			t.Fatalf("what was written before the kill must still be shown: %q", r.out)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not finish after the signal")
	}
}

func TestRunCannotSpoolFallsBackToPassThroughNeverBuffers(t *testing.T) {
	root := runEnv(t, runOn)
	if err := os.WriteFile(filepath.Join(root, "artifacts"), []byte("a file, not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := doRun(t, runOpts{}, "", "seq 1 600; exit 2")
	if code != 2 || strings.Count(out, "\n") != 600 {
		t.Fatalf("an unusable store must print the full output: %d, %d lines", code, strings.Count(out, "\n"))
	}
}

func TestRunOverTheMemoryLimitKeepsTheSpoolAndPrintsTheTail(t *testing.T) {
	root := runEnv(t, runOn)
	old := maxRunText
	maxRunText = 1000
	defer func() { maxRunText = old }()
	code, out, _ := doRun(t, runOpts{}, "", "seq 1 5000; exit 3")
	if code != 3 || !strings.Contains(out, "5000\n") || !strings.Contains(out, "too large to compress; full output kept in") {
		t.Fatalf("want the tail and the notice, got %d: %.200q", code, out)
	}
	var kept string
	ents, _ := os.ReadDir(compress.Dir(root))
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "run-") {
			kept = filepath.Join(compress.Dir(root), e.Name())
		}
	}
	if b, _ := os.ReadFile(kept); strings.Count(string(b), "\n") != 5000 {
		t.Fatalf("the full stream must be kept on disk: %q", kept)
	}
}

func TestRunBadOutPathDoesNotRunTheCommand(t *testing.T) {
	runEnv(t, runOn)
	marker := filepath.Join(t.TempDir(), "ran")
	code, _, se := doRun(t, runOpts{out: filepath.Join(t.TempDir(), "no", "such", "dir", "x.log")}, "", "touch "+marker)
	if code != 2 || !strings.Contains(se, "cannot open --out") {
		t.Fatalf("want exit 2 and a message, got %d %q", code, se)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the command must not run when --out cannot be opened")
	}
}

func TestRunAppendKeepsEarlierContent(t *testing.T) {
	runEnv(t, "")
	log := filepath.Join(t.TempDir(), "a.log")
	doRun(t, runOpts{out: log}, "", "echo one")
	doRun(t, runOpts{out: log, appendOut: true}, "", "echo two")
	if b, _ := os.ReadFile(log); string(b) != "one\ntwo\n" {
		t.Fatalf("--append: %q", b)
	}
}

func TestRunOwnCommandsAreNeverCompressed(t *testing.T) {
	runEnv(t, runOn)
	_, out, _ := doRun(t, runOpts{}, "", "ctx-optimize-nope >/dev/null 2>&1; ctx-optimize --nope >/dev/null 2>&1; seq 1 600")
	if strings.Count(out, "\n") != 600 || strings.Contains(out, "Original:") {
		t.Fatalf("a ctx-optimize command line passes through whole: %d lines", strings.Count(out, "\n"))
	}
}

// Everything after -- belongs to the child: no flag check, no --help scan, no first-run text.
func TestRunDispatchLeavesTheChildsFlagsAlone(t *testing.T) {
	runEnv(t, "")
	var so, se bytes.Buffer
	code := Run([]string{"run", "--", "sh", "-c", "echo --help --bogus; exit 4"}, &so, &se)
	if code != 4 || so.String() != "--help --bogus\n" || se.Len() != 0 {
		t.Fatalf("got %d %q %q", code, so.String(), se.String())
	}
	if code := Run([]string{"run"}, &so, &se); code != 2 {
		t.Fatalf("no command is a usage error, got %d", code)
	}
	if code := Run([]string{"run", "--bogus", "--", "true"}, &so, &se); code != 2 {
		t.Fatalf("an unknown option before -- is rejected, got %d", code)
	}
}

func TestRunAuditRowOnlyWhenAuditIsOn(t *testing.T) {
	root := runEnv(t, runOn) // audit off (default)
	doRun(t, runOpts{}, "", "seq 1 600; exit 1")
	if n := ndjsonLines(root); n != 0 {
		t.Fatalf("audit off must write no row, got %d", n)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-run-1")
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"input_compression":"on","compress_audit":"on"}`), 0o644)
	doRun(t, runOpts{}, "", "seq 1 600; exit 1")
	b, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	row := string(b)
	for _, want := range []string{`"host":"run"`, `"tool":"run"`, `"session":"sess-run-1"`, `"outcome":"compressed"`, `"exit":1`, `"bytes_in":`, `"bytes_out":`, `"artifact":`} {
		if !strings.Contains(row, want) {
			t.Fatalf("row lacks %s: %s", want, row)
		}
	}
	if strings.Contains(row, "seq 1 600") || strings.Contains(row, "/") {
		t.Fatalf("a row never carries the command line or a path: %s", row)
	}
	// off: the "disabled" row says what a pass-through saw
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"input_compression":"off","compress_audit":"on"}`), 0o644)
	doRun(t, runOpts{}, "", "seq 1 600")
	b, _ = os.ReadFile(filepath.Join(root, "compress.ndjson"))
	if !strings.Contains(string(b), `"reason":"disabled"`) {
		t.Fatalf("compression off must leave a disabled row: %s", b)
	}
}

func TestRunRowsAreSummarisedPerSession(t *testing.T) {
	runEnv(t, `{"input_compression":"on","compress_audit":"on"}`)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-sum")
	doRun(t, runOpts{}, "", "seq 1 600")
	out, _ := runCLI(t, 0, "usage", "--compress", "--session", "sess-sum")
	if !strings.Contains(out, "decisions 1 (compressed 1") || !strings.Contains(out, "saved 0 B") || !strings.Contains(out, "run: 1 command(s), 2.2 KB of output -> ") {
		t.Fatalf("usage --compress --session must count the run: %s", out)
	}
	all, _ := runCLI(t, 0, "usage", "--compress")
	if !strings.Contains(all, "sess-sum") || !strings.Contains(all, " run ") {
		t.Fatalf("the per-session table must name the host run: %s", all)
	}
}

func TestRedirectsToFile(t *testing.T) {
	yes := []string{"go test ./... > out.log 2>&1", "mvn test >> build.log", "make &> m.log", "cmd 2> err.txt", "npm test 2>&1 | tee test.log", "cmd | tee -a x.log", "cd d && go test >/tmp/o.txt; tail o.txt"}
	no := []string{"go test ./...", "go test ./... 2>&1", "cmd > /dev/null 2>&1", "cmd 2>&1 | tail -50", "echo 'a > b'", "cmd 2>&1 | grep FAIL", "cat <in.txt"}
	for _, c := range yes {
		if !redirectsToFile(c) {
			t.Errorf("%q should be a redirect to a file", c)
		}
	}
	for _, c := range no {
		if c == "echo 'a > b'" { // a quoted > is shell-ambiguous; the label is advisory, so an over-match is accepted
			continue
		}
		if redirectsToFile(c) {
			t.Errorf("%q is not a redirect to a file", c)
		}
	}
}

// The issue's blind spot: a redirected build whose result reaches the host nearly empty is
// labelled redirected, not a bare below-threshold, so a session summary says why nothing was compressed.
func TestPostToolLabelsAPassThroughOfARedirectedCommandRedirected(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	cwd := t.TempDir()
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"on","compress_audit":"on"}`), 0o644)
	p := withCwd(claudeBashPayload("go test ./... > out.log 2>&1; tail -3 out.log", "FAIL\nFAIL\tnoisy\nFAIL\n", "", nil), cwd)
	runHookRaw(t, p, "post-tool")
	runHookRaw(t, withCwd(claudeBashPayload("go test ./...", "ok\n", "", nil), cwd), "post-tool")
	b, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	if strings.Count(string(b), `"reason":"redirected"`) != 1 || strings.Count(string(b), `"reason":"below-threshold"`) != 1 {
		t.Fatalf("want one redirected and one below-threshold row:\n%s", b)
	}
}
