package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
)

func scen(t *testing.T, json string) Scenario {
	t.Helper()
	s, err := Parse([]byte(json))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const bigShell = `{"schema":"e2e.scenario/v1","name":"big","prompt":"go","script":{"steps":[{"shell":"seq 1 3000"}]},
 "expect":{"min_requests":2,"usage":"required","tool_results":[{"index":0,"min_bytes":10000,"contains":["3000"]}]}}`

func opts(t *testing.T) Options {
	return Options{Mode: Script, TmpParent: t.TempDir(), Timeout: 30 * time.Second}
}

func TestScriptMode_BothWires(t *testing.T) {
	for _, w := range []string{"anthropic", "responses"} {
		t.Run(w, func(t *testing.T) {
			r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: w}, opts(t))
			if !r.Pass {
				t.Fatalf("failed: %v\nstdout: %s\nstderr: %s", r.Failures, r.StdoutTail, r.StderrTail)
			}
			if r.ModelCalls != 2 || !r.HostUsage.Found {
				t.Fatalf("calls=%d usage=%+v", r.ModelCalls, r.HostUsage)
			}
			for _, rec := range r.Requests {
				if rec.Model && !rec.CredDummy {
					t.Fatalf("a model request did not carry the dummy credential: %+v", rec)
				}
			}
		})
	}
}

func TestRecordThenStrictReplay(t *testing.T) {
	tapes := t.TempDir()
	o := opts(t)
	o.Mode, o.TapeDir = Record, tapes
	sc := scen(t, bigShell)
	r := RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic"}, o)
	if !r.Pass || r.TapePath == "" {
		t.Fatalf("record failed: %v", r.Failures)
	}
	raw, _ := os.ReadFile(r.TapePath)
	if strings.Contains(string(raw), "fake-key-not-real") {
		t.Fatal("the dummy key was written into the tape")
	}
	if strings.Contains(string(raw), o.TmpParent) {
		t.Fatal("the run's temp root leaked into the tape unnormalised")
	}
	o.Mode = Replay
	r = RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic"}, o)
	if !r.Pass {
		t.Fatalf("replay of the recording failed: %v", r.Failures)
	}
	// strict: the host now sends a different tool result -> mismatch, a FAILURE
	r = RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic", salt: "different"}, o)
	if r.Pass || !hasFail(r, "mismatch") {
		t.Fatalf("strict replay accepted a changed tool result: pass=%v %v", r.Pass, r.Failures)
	}
}

func TestReplayMissAndUnconsumed(t *testing.T) {
	tapes := t.TempDir()
	o := opts(t)
	o.Mode, o.TapeDir = Record, tapes
	sc := scen(t, bigShell)
	if r := RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic"}, o); !r.Pass {
		t.Fatal(r.Failures)
	}
	// a scenario whose host asks for MORE than was recorded: a request with no fixture fails closed
	two := scen(t, `{"schema":"e2e.scenario/v1","name":"big","prompt":"go","script":{"steps":[{"shell":"seq 1 3000"},{"shell":"seq 1 5"}]},"expect":{}}`)
	o.Mode = Replay
	r := RunOne(context.Background(), two, fakeAdapter{wire: "anthropic"}, o)
	// the tape holds 2 exchanges (tool_results=0 and =1); replay serves tool_results=1 once; the host then ends. No miss:
	// so make the miss real by dropping the second fixture from the tape.
	_ = r
	tp := TapePathFor(tapes, "big", "claude")
	raw, _ := os.ReadFile(tp)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected header+2 exchanges, got %d lines", len(lines))
	}
	os.WriteFile(tp, []byte(strings.Join(lines[:2], "\n")+"\n"), 0o644) // header + first exchange only
	r = RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic"}, o)
	if r.Pass || !hasFail(r, "miss") {
		t.Fatalf("a request with no fixture must fail the run: %v", r.Failures)
	}
	// an extra, never-asked fixture is reported as unconsumed
	os.WriteFile(tp, []byte(strings.Join(append(lines, lines[1]), "\n")+"\n"), 0o644)
	r = RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic"}, o)
	if r.Pass || !hasFail(r, "unconsumed") {
		t.Fatalf("an unconsumed fixture must fail the run: %v", r.Failures)
	}
}

func hasFail(r Result, sub string) bool {
	for _, f := range r.Failures {
		if strings.Contains(f, sub) {
			return true
		}
	}
	return false
}

func TestFaults(t *testing.T) {
	sc := func(f string, extra string) Scenario {
		return scen(t, `{"schema":"e2e.scenario/v1","name":"f","prompt":"go","faults":"`+f+`","script":{"steps":[{"shell":"echo hi"}]},"expect":{`+extra+`}}`)
	}
	for _, f := range []string{"429@1", "500@1", "truncate@1:200", "broken@1"} {
		t.Run(f, func(t *testing.T) {
			r := RunOne(context.Background(), sc(f, `"min_requests":3`), fakeAdapter{wire: "anthropic"}, opts(t))
			if !r.Pass {
				t.Fatalf("host did not recover from %s: %v %s", f, r.Failures, r.StdoutTail)
			}
			faulted := false
			for _, rec := range r.Requests {
				if rec.Fault != "" {
					faulted = true
				}
			}
			if !faulted {
				t.Fatalf("no request log entry shows the fault %s", f)
			}
		})
	}
	t.Run("stall is bounded by the outer timeout and the process group is killed", func(t *testing.T) {
		o := opts(t)
		o.Timeout = 2 * time.Second
		r := RunOne(context.Background(), sc("stall@1", `"timed_out":true`), fakeAdapter{wire: "anthropic"}, o)
		if !r.Pass || !r.TimedOut {
			t.Fatalf("pass=%v timedOut=%v %v", r.Pass, r.TimedOut, r.Failures)
		}
		if r.DurationMs > 8000 {
			t.Fatalf("took %d ms: the kill did not happen at the timeout", r.DurationMs)
		}
	})
}

func TestForeignCredentialFailsTheRunWithoutPrintingIt(t *testing.T) {
	secret := "sk-live-ABCDEFGHIJKLMNOPQRSTUV"
	r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic", key: secret}, opts(t))
	if r.Pass || !hasFail(r, "foreign-credential") {
		t.Fatalf("a non-dummy credential must fail the run: %v", r.Failures)
	}
	if strings.Contains(string(JSON([]Result{r}, true)), secret) {
		t.Fatal("the foreign credential value appears in the result")
	}
}

func TestIsolation_EnvAllowlistAndPins(t *testing.T) {
	t.Setenv("MY_SECRET_TOKEN", "should-not-leak")
	t.Setenv("ANTHROPIC_API_KEY", "should-not-leak-either")
	sc := scen(t, bigShell)
	o := opts(t)
	o.Keep = true
	r := RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic", dumpEnv: true}, o)
	if !r.Pass {
		t.Fatalf("%v", r.Failures)
	}
	// the fake host printed its whole environment (names, then every value that carries the
	// caller's secrets) into host.stdout, kept in the run root
	out, err := os.ReadFile(filepath.Join(r.WorkDir, "host.stdout"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		if n, ok := strings.CutPrefix(line, "ENV:"); ok {
			names = strings.Split(n, ",")
		}
	}
	if len(names) == 0 {
		t.Fatalf("the fake host printed no environment:\n%s", out)
	}
	for _, n := range names {
		if n == "MY_SECRET_TOKEN" {
			t.Fatalf("the caller's MY_SECRET_TOKEN reached the host (env: %v)", names)
		}
	}
	if strings.Contains(string(out), "should-not-leak") {
		t.Fatalf("a caller secret value reached the host:\n%s", out)
	}
	if !strings.Contains(string(out), "HOME:"+r.WorkDir) {
		t.Fatalf("HOME is not inside the run root %s:\n%s", r.WorkDir, out)
	}
	e, err := host.NewEnv(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := e.Base()
	for k := range base {
		u := strings.ToUpper(k)
		if strings.Contains(u, "KEY") || strings.Contains(u, "TOKEN") || strings.Contains(u, "SECRET") || strings.Contains(u, "PASSWORD") {
			t.Fatalf("base env carries a secret-looking name %s", k)
		}
	}
	for _, k := range []string{"HOME", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME"} {
		if !e.Inside(base[k]) {
			t.Fatalf("%s=%s is not inside the isolated root %s", k, base[k], e.Root)
		}
	}
}

func TestEgressGuardRecordsAndRefuses(t *testing.T) {
	r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic", egress: "connect"}, opts(t))
	if !r.Pass {
		t.Fatalf("%v", r.Failures)
	}
	found := false
	for _, d := range r.EgressDenied {
		if strings.HasPrefix(d, "example.invalid") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the stray CONNECT was not denied and inventoried: %v", r.EgressDenied)
	}
}

func TestTripwireAndSetupHooks(t *testing.T) {
	real := filepath.Join(t.TempDir(), "real-config.json")
	os.WriteFile(real, []byte("{}"), 0o644)
	reg := &Registry{
		GuardPaths: func(string) []string { return []string{real} },
		Setups: map[string]SetupFunc{
			"ok": func(ctx context.Context, s *SetupCtx) error {
				res := s.Exec(nil, "sh", "-c", "echo $HOME > "+filepath.Join(s.Env.Proj, "home.txt"))
				if res.ExitCode != 0 {
					return os.ErrInvalid
				}
				b, _ := os.ReadFile(filepath.Join(s.Env.Proj, "home.txt"))
				if !s.Env.Inside(strings.TrimSpace(string(b))) {
					return os.ErrPermission
				}
				return nil
			},
			"touches-real": func(ctx context.Context, s *SetupCtx) error {
				return os.WriteFile(real, []byte(`{"changed":true}`), 0o644)
			},
			"fails": func(ctx context.Context, s *SetupCtx) error { return os.ErrClosed },
		},
	}
	mk := func(setup string) Scenario {
		return scen(t, `{"schema":"e2e.scenario/v1","name":"s","prompt":"go","setup":["`+setup+`"],"script":{"steps":[{"shell":"echo hi"}]},"expect":{}}`)
	}
	o := opts(t)
	o.Registry = reg
	if r := RunOne(context.Background(), mk("ok"), fakeAdapter{wire: "anthropic"}, o); !r.Pass {
		t.Fatalf("%v", r.Failures)
	}
	if r := RunOne(context.Background(), mk("touches-real"), fakeAdapter{wire: "anthropic"}, o); r.Pass || !hasFail(r, "tripwire") {
		t.Fatalf("the tripwire missed a changed real config: %v", r.Failures)
	}
	if r := RunOne(context.Background(), mk("fails"), fakeAdapter{wire: "anthropic"}, o); r.Pass || !hasFail(r, "setup") {
		t.Fatalf("%v", r.Failures)
	}
	if r := RunOne(context.Background(), mk("nope"), fakeAdapter{wire: "anthropic"}, o); r.Pass || !hasFail(r, "not registered") {
		t.Fatalf("%v", r.Failures)
	}
}

func TestRequestContainsProbe(t *testing.T) {
	sc := scen(t, `{"schema":"e2e.scenario/v1","name":"p","prompt":"go","script":{"steps":[{"shell":"echo hi"}]},"expect":{"request_contains":["ctx-optimize: use the store"]}}`)
	if r := RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic", hookText: " ctx-optimize: use the store"}, opts(t)); !r.Pass {
		t.Fatalf("%v", r.Failures)
	}
	if r := RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic"}, opts(t)); r.Pass {
		t.Fatal("a request that never carried the text passed")
	}
}

func TestSkipsAreHonest(t *testing.T) {
	r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic", notInstal: true}, opts(t))
	if r.Pass || r.Skipped == "" {
		t.Fatalf("a missing host must be skipped, not passed: %+v", r)
	}
	r = RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic", notSupp: true}, opts(t))
	if r.Pass || !hasFail(r, "no verified fake-model path") {
		t.Fatalf("a detect-only host must fail loudly on Prepare: %+v", r.Failures)
	}
}

func TestScenarioValidation(t *testing.T) {
	bad := map[string]string{
		"schema":   `{"schema":"e2e.scenario/v9","name":"x","prompt":"p","script":{"steps":[{"text":"a"}]}}`,
		"noname":   `{"schema":"e2e.scenario/v1","prompt":"p","script":{"steps":[{"text":"a"}]}}`,
		"nosteps":  `{"schema":"e2e.scenario/v1","name":"x","prompt":"p","script":{"steps":[]}}`,
		"twofield": `{"schema":"e2e.scenario/v1","name":"x","prompt":"p","script":{"steps":[{"text":"a","shell":"b"}]}}`,
		"fault":    `{"schema":"e2e.scenario/v1","name":"x","prompt":"p","faults":"nope@1","script":{"steps":[{"text":"a"}]}}`,
		"host":     `{"schema":"e2e.scenario/v1","name":"x","prompt":"p","hosts":["vim"],"script":{"steps":[{"text":"a"}]}}`,
	}
	for k, s := range bad {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("%s: accepted an invalid scenario", k)
		}
	}
}
