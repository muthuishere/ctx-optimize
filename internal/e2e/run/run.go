package run

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/sim"
	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

// Mode is the traffic mode of a run.
type Mode string

const (
	Script Mode = "script" // host -> proxy -> in-process simulator
	Replay Mode = "replay" // host -> proxy -> tape, strict, no upstream
	Record Mode = "record" // host -> proxy -> simulator, stores a tape (loopback upstream only)
)

// SetupCtx is what a setup hook gets: the isolated environment and a way to run a command in it.
type SetupCtx struct {
	Env     *host.Env
	Adapter host.Adapter
	// Exec runs argv with the isolated base environment (plus extra), under a timeout.
	Exec func(extra map[string]string, argv ...string) host.Result
	// Fixture registers a synthetic input file the trace compares with what reached the model.
	Fixture func(path string)
}

// CheckCtx is what a post-run check gets.
type CheckCtx struct {
	Arg      string // the part after "=" in a "name=arg" check spec
	Env      *host.Env
	Adapter  host.Adapter
	Requests []proxy.Record
}

// CheckFunc is a named post-run check; it returns its failures.
type CheckFunc func(ctx context.Context, c *CheckCtx) []string

// SetupFunc is a named hook a scenario lists in "setup".
type SetupFunc func(ctx context.Context, s *SetupCtx) error

// Registry is how a project plugs scenarios and hooks into the engine.
type Registry struct {
	Setups map[string]SetupFunc
	Checks map[string]CheckFunc
	// GuardPaths adds project config paths to the tripwire (given the real home).
	GuardPaths func(home string) []string
	// TraceSource adds project events (e.g. an audit log) to a run's trace after the host exits.
	TraceSource func(ctx context.Context, env *host.Env, b *trace.Builder)
}

// Options configure a run.
type Options struct {
	Mode      Mode
	TapeDir   string // replay reads <TapeDir>/<scenario>.<host>.jsonl, record writes it
	Timeout   time.Duration
	Keep      bool
	TmpParent string
	// NoEgressGuard disables the deny-all forward proxy in the child's environment.
	NoEgressGuard bool
	// StrictToolResults compares tool-result text with the tape in replay (default true in replay).
	LooseToolResults bool
	FaultsOverride   string
	Registry         *Registry
	// TraceDir, when set, traces every run (hooks recorded where the host has them) and writes
	// <scenario>.<host>.trace.jsonl plus a .timeline.txt and .tree.txt there.
	TraceDir string
}

// Result is the outcome of one scenario on one host.
type Result struct {
	Scenario     string          `json:"scenario"`
	Host         string          `json:"host"`
	HostVersion  string          `json:"host_version,omitempty"`
	HostStatus   string          `json:"host_status,omitempty"` // verified only when this version is in the verified-version record
	Mode         Mode            `json:"mode"`
	Pass         bool            `json:"pass"`
	Skipped      string          `json:"skipped,omitempty"`
	Note         string          `json:"note,omitempty"`
	Failures     []string        `json:"failures,omitempty"`
	ExitCode     int             `json:"exit_code"`
	TimedOut     bool            `json:"timed_out,omitempty"`
	DurationMs   int64           `json:"duration_ms"`
	ModelCalls   int             `json:"model_calls"`
	HostUsage    host.HostUsage  `json:"host_usage"`
	Requests     []proxy.Record  `json:"requests,omitempty"`
	Problems     []proxy.Problem `json:"problems,omitempty"`
	EgressDenied []string        `json:"egress_denied,omitempty"`
	// EgressGuard says what guarded this run: "sandbox+proxy: ..." (macOS: every non-harness
	// connection and DNS lookup is blocked and reported), "proxy-only: ..." (only egress that
	// honours HTTP(S)_PROXY is caught), or "off".
	EgressGuard string `json:"egress_guard"`
	// EgressViolations are the network accesses the sandbox blocked (process: kind target).
	EgressViolations []string `json:"egress_violations,omitempty"`
	// EgressKnown are the blocked attempts the adapter declares (host.KnownEgress: exact target,
	// in its version range), each "kind target (blocked): reason"; EgressSummary says how many.
	EgressKnown   []string `json:"egress_known,omitempty"`
	EgressSummary string   `json:"egress_summary,omitempty"`
	// EgressDeclared are the declarations that applied to this host version (for UnseenKnown).
	EgressDeclared []string      `json:"egress_declared,omitempty"`
	GuardPaths     int           `json:"guard_paths"`
	GuardChanged   []string      `json:"guard_changed,omitempty"`
	TapePath       string        `json:"tape,omitempty"`
	WorkDir        string        `json:"work_dir,omitempty"`
	StdoutTail     string        `json:"stdout_tail,omitempty"`
	StderrTail     string        `json:"stderr_tail,omitempty"`
	Trace          *TraceSummary `json:"trace,omitempty"`
}

// TraceSummary is what a traced run reports about its trace.
type TraceSummary struct {
	Path       string              `json:"path,omitempty"`
	Events     int                 `json:"events"`
	Sources    []string            `json:"sources"`
	HookEvents []string            `json:"hook_events,omitempty"` // the hook events installed
	Coverage   map[string][]string `json:"coverage"`
	Trace      *trace.Trace        `json:"-"`
}

func tail(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return "..." + string(b[len(b)-n:])
}

// TapePathFor is where a scenario/host tape lives.
func TapePathFor(dir, scenario, hostName string) string {
	return filepath.Join(dir, scenario+"."+hostName+".jsonl")
}

// RunOne runs one scenario on one host. It never panics on a host failure: the outcome is in Result.
func RunOne(ctx context.Context, sc Scenario, ad host.Adapter, opt Options) Result {
	res := Result{Scenario: sc.Name, Host: ad.Name(), Mode: opt.Mode}
	if res.Mode == "" {
		res.Mode = Script
		opt.Mode = Script
	}
	exp := sc.ExpectFor(ad.Name())
	res.Note = exp.Note
	if !sc.AppliesTo(ad.Name()) {
		res.Skipped = "scenario does not target this host"
		return res
	}
	if !sc.AllowsMode(opt.Mode) {
		res.Skipped = "scenario is not defined for " + string(opt.Mode) + " mode"
		return res
	}
	if exp.Skip != "" {
		res.Skipped = exp.Skip
		return res
	}
	cap := ad.Detect(ctx)
	res.HostVersion, res.HostStatus = cap.Version, cap.Status
	if !cap.Installed {
		res.Skipped = cap.Reason
		if res.Skipped == "" {
			res.Skipped = ad.Name() + " is not installed"
		}
		return res
	}
	env, err := host.NewEnv(opt.TmpParent)
	if err != nil {
		res.Failures = append(res.Failures, "isolated root: "+err.Error())
		return res
	}
	if opt.Keep {
		res.WorkDir = env.Root
	} else {
		defer env.Remove()
	}
	home, _ := os.UserHomeDir()
	paths := host.StandardGuardPaths()
	if opt.Registry != nil && opt.Registry.GuardPaths != nil {
		paths = append(paths, opt.Registry.GuardPaths(home)...)
	}
	trip := host.NewTripwire(paths)
	res.GuardPaths = trip.Paths()

	norm := tape.NewNormalizer(env.Root)
	if v, ok := ad.(host.Volatiler); ok {
		norm.Volatile = v.Volatile()
	}
	faultSpec := sc.Faults
	if opt.FaultsOverride != "" {
		faultSpec = opt.FaultsOverride
	}
	faults, err := proxy.ParseFaults(faultSpec)
	if err != nil {
		res.Failures = append(res.Failures, err.Error())
		return res
	}

	// backend per mode
	var backend proxy.Backend
	var replay *proxy.Replay
	var rec *proxy.Recorder
	simulator := sim.New(sc.Script)
	simulator.Vars = map[string]string{"PROJ": env.Proj, "ROOT": env.Root}
	var threads []string
	for _, th := range sc.Script.Threads {
		threads = append(threads, th.Match)
	}
	tracing := opt.TraceDir != "" || exp.Trace != nil
	var fixtures []string
	switch opt.Mode {
	case Script:
		backend = simulator
	case Record:
		rec = &proxy.Recorder{Next: simulator, Norm: norm}
		backend = rec
	case Replay:
		if opt.TapeDir == "" {
			res.Failures = append(res.Failures, "replay needs a tape directory (--tapes)")
			return res
		}
		tp := TapePathFor(opt.TapeDir, sc.Name, ad.Name())
		f, err := os.Open(tp)
		if err != nil {
			res.Failures = append(res.Failures, "replay: no tape for this scenario and host: "+tp)
			return res
		}
		t, err := tape.Read(f)
		f.Close()
		if err != nil {
			res.Failures = append(res.Failures, "replay: "+err.Error())
			return res
		}
		replay = proxy.NewReplay(t, !opt.LooseToolResults, norm)
		backend = replay
		res.TapePath = tp
	default:
		res.Failures = append(res.Failures, fmt.Sprintf("unknown mode %q", opt.Mode))
		return res
	}
	var probes []string
	probes = append(probes, exp.RequestContains...)
	probes = append(probes, exp.RequestAbsent...)
	px := proxy.New(proxy.Config{Backend: backend, Faults: faults, Norm: norm, Probes: probes, Threads: threads})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		res.Failures = append(res.Failures, "listen: "+err.Error())
		return res
	}
	srv := &http.Server{Handler: px}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	env.ModelURL = "http://" + ln.Addr().String()

	var deny *proxy.Deny
	var sandbox *host.Sandbox
	res.EgressGuard = "off (--no-egress-guard)"
	if !opt.NoEgressGuard {
		if deny, err = startDeny(); err != nil {
			res.Failures = append(res.Failures, "egress guard: the deny proxy did not start: "+err.Error())
			return res
		}
		defer deny.Close()
		env.DenyURL = deny.URL()
		res.EgressGuard = "proxy-only (catches only proxy-respecting egress)"
		if ok, why := sandboxSupport(); ok {
			sandbox = &host.Sandbox{AllowPorts: []int{portOf(ln.Addr().String()), portOf(deny.Addr())}, Tag: "ctxe2e-" + randomTag()}
			res.EgressGuard = "sandbox+proxy: " + why
		} else {
			res.EgressGuard = "proxy-only: " + why
		}
	}

	timeout := opt.Timeout
	if sc.TimeoutSec > 0 && opt.Timeout == 0 {
		timeout = time.Duration(sc.TimeoutSec) * time.Second
	}
	if timeout == 0 {
		timeout = 90 * time.Second
	}

	// setup hooks (project specific), then the adapter's provider config
	if opt.Registry != nil || len(sc.Setup) > 0 {
		sctx := &SetupCtx{Env: env, Adapter: ad, Exec: func(extra map[string]string, argv ...string) host.Result {
			e := env.Base()
			for k, v := range extra {
				e[k] = v
			}
			return host.Exec(ctx, host.Cmd{Argv: argv, Env: e, Dir: env.Proj, Timeout: 60 * time.Second})
		}, Fixture: func(p string) { fixtures = append(fixtures, p) }}
		for _, name := range sc.Setup {
			fn, ok := lookupSetup(opt.Registry, name)
			if !ok {
				res.Failures = append(res.Failures, fmt.Sprintf("setup hook %q is not registered", name))
				return res
			}
			if err := fn(ctx, sctx); err != nil {
				res.Failures = append(res.Failures, fmt.Sprintf("setup %q: %v", name, err))
				return res
			}
		}
	}
	launch, err := ad.Prepare(env, sc.Prompt)
	if err != nil {
		res.Failures = append(res.Failures, "prepare: "+err.Error())
		return res
	}
	var hookDir string
	var hookEvents []string
	if th, ok := ad.(host.TraceHooker); ok && tracing {
		if hookDir, err = traceRecorder(env); err == nil {
			rec := filepath.Join(env.Root, "trace-bin", "record-hook")
			hookEvents, err = th.InstallTraceHooks(env, func(ev string) string { return rec + " " + ev })
		}
		if err != nil {
			res.Failures = append(res.Failures, "trace hooks: "+err.Error())
			return res
		}
	}
	started := time.Now()
	argv := launch.Argv
	if sandbox != nil {
		sandbox.AllowPorts = append(sandbox.AllowPorts, launch.LoopbackPorts...)
	}
	if sandbox != nil {
		argv = sandbox.Wrap(argv)
	}
	hr := host.Exec(ctx, host.Cmd{Argv: argv, Env: launch.Env, Dir: launch.Dir, Timeout: timeout})
	res.ExitCode, res.TimedOut, res.DurationMs = hr.ExitCode, hr.TimedOut, hr.Duration.Milliseconds()
	res.StdoutTail, res.StderrTail = tail(hr.Stdout, 600), tail(hr.Stderr, 600)
	_ = os.WriteFile(filepath.Join(env.Root, "host.stdout"), hr.Stdout, 0o600) // inside the run root (kept only with --keep)
	_ = os.WriteFile(filepath.Join(env.Root, "host.stderr"), hr.Stderr, 0o600)
	if launch.ParseUsage != nil {
		res.HostUsage = launch.ParseUsage(hr.Stdout)
	}
	srv.Close()

	res.Requests = px.Records()
	res.ModelCalls = len(modelRecords(res.Requests))
	res.Problems = px.Problems()
	if replay != nil && !hr.TimedOut {
		for _, u := range replay.Unconsumed() {
			res.Problems = append(res.Problems, proxy.Problem{Kind: "unconsumed", Detail: u})
		}
	}
	if deny != nil {
		res.EgressDenied = deny.Denied()
	}
	var attempts []egressAttempt
	for _, d := range res.EgressDenied {
		attempts = append(attempts, egressAttempt{Key: host.EgressProxy + " " + d, Show: "the host tried to reach " + d + " through the proxy (denied)"})
	}
	if sandbox != nil {
		vs, err := sandbox.Violations(ctx, started)
		for _, v := range vs {
			res.EgressViolations = append(res.EgressViolations, v.String())
			attempts = append(attempts, egressAttempt{Key: v.Key(), Show: "the sandbox denied " + v.String()})
		}
		if err != nil {
			res.Failures = append(res.Failures, "egress guard: "+err.Error())
		}
	}
	known, egressFails, active := egressVerdict(ad.Name(), cap.Version, host.KnownEgressOf(ad), attempts, deny != nil, sandbox != nil, res.EgressGuard)
	res.EgressKnown, res.EgressDeclared = known, active
	if len(known) > 0 {
		res.EgressSummary = fmt.Sprintf("%d known attempt(s) blocked", len(known))
	}
	if opt.Mode == Replay { // strict replay: nothing reaches past the harness but what is declared AND blocked
		res.Failures = append(res.Failures, egressFails...)
	}
	res.Failures = append(res.Failures, declarationErrors(ad.Name(), host.KnownEgressOf(ad))...) // every mode
	res.GuardChanged = trip.Changed()

	res.Failures = append(res.Failures, Evaluate(exp, res.Requests, hr, res.HostUsage)...)
	if tracing {
		b := trace.NewBuilder(sc.Name, ad.Name(), cap.Version, string(opt.Mode), started, norm)
		for _, f := range fixtures {
			b.Fixture(f)
		}
		reasons := map[string]string{}
		for _, k := range res.EgressKnown {
			key, reason, _ := strings.Cut(k, " (blocked): ")
			reasons[key] = reason
		}
		var denied []trace.Egress
		for _, a := range attempts {
			r, ok := reasons[a.Key]
			denied = append(denied, trace.Egress{Address: a.Key, Known: ok, Reason: r})
		}
		b.FromHarness(started, hr.Duration, hr.ExitCode, hr.TimedOut, denied, res.GuardChanged)
		b.FromProxy(res.Requests)
		b.Native(ad.Name(), hr.Stdout)
		if hookDir != "" {
			b.FromHooks(hookDir)
		}
		if opt.Registry != nil && opt.Registry.TraceSource != nil {
			opt.Registry.TraceSource(ctx, env, b)
		}
		tr := b.Build()
		res.Trace = &TraceSummary{Events: len(tr.Events), Sources: tr.Header.Sources, HookEvents: hookEvents, Coverage: tr.Coverage(), Trace: tr}
		if opt.TraceDir != "" {
			p, err := writeTrace(opt.TraceDir, sc.Name, ad.Name(), tr)
			if err != nil {
				res.Failures = append(res.Failures, "trace: "+err.Error())
			}
			res.Trace.Path = p
		}
		if exp.Trace != nil {
			res.Failures = append(res.Failures, trace.Check(tr, *exp.Trace)...) // includes Mislabeled
		} else {
			res.Failures = append(res.Failures, trace.Mislabeled(tr)...)
		}
	}
	for _, name := range exp.Checks {
		fn, arg := lookupCheck(opt.Registry, name)
		if fn == nil {
			res.Failures = append(res.Failures, fmt.Sprintf("check %q is not registered", name))
			continue
		}
		for _, f := range fn(ctx, &CheckCtx{Arg: arg, Env: env, Adapter: ad, Requests: res.Requests}) {
			res.Failures = append(res.Failures, name+": "+f)
		}
	}
	for _, p := range res.Problems {
		res.Failures = append(res.Failures, p.Kind+": "+p.Detail)
	}
	for _, g := range res.GuardChanged {
		res.Failures = append(res.Failures, "tripwire: the real config "+g+" changed during the run")
	}
	if opt.Mode == Record && rec != nil && len(res.Failures) == 0 {
		if opt.TapeDir == "" {
			res.Failures = append(res.Failures, "record needs a tape directory (--tapes)")
		} else if err := os.MkdirAll(opt.TapeDir, 0o755); err != nil {
			res.Failures = append(res.Failures, err.Error())
		} else {
			wk := wire.Anthropic
			for _, r := range res.Requests { // the agent loop's wire (a side call may use another)
				if r.Model && !r.Side && r.Wire != "" {
					wk = wire.Kind(r.Wire)
					break
				}
			}
			t := rec.Tape(tape.Header{Wire: string(wk), Host: ad.Name(), HostVersion: cap.Version,
				Note: "recorded from the scripted simulator in a synthetic temp repo; scenario " + sc.Name})
			tp := TapePathFor(opt.TapeDir, sc.Name, ad.Name())
			var buf bytes.Buffer
			if err := t.Write(&buf); err != nil {
				res.Failures = append(res.Failures, "record: "+err.Error())
			} else if err := os.WriteFile(tp, buf.Bytes(), 0o644); err != nil {
				res.Failures = append(res.Failures, "record: "+err.Error())
			} else {
				res.TapePath = tp
			}
		}
	}
	res.Pass = len(res.Failures) == 0
	return res
}

// JSON renders a result list (requests omitted unless asked).
func JSON(rs []Result, withRequests bool) []byte {
	if !withRequests {
		cp := make([]Result, len(rs))
		copy(cp, rs)
		for i := range cp {
			cp[i].Requests = nil
		}
		rs = cp
	}
	b, _ := json.MarshalIndent(rs, "", "  ")
	return b
}
