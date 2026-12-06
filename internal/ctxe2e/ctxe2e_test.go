package ctxe2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/e2e/cli"
	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/run"
	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
)

var verified = []string{"claude", "codex", "copilot", "opencode", "grok", "agy"}

func TestScenariosAreValidAndTheirHooksExist(t *testing.T) {
	ss, err := run.LoadAll(Scenarios())
	if err != nil || len(ss) < 5 {
		t.Fatalf("%d scenarios, err=%v", len(ss), err)
	}
	reg := Registry(nil)
	for _, s := range ss {
		for _, name := range s.Setup {
			if reg.Setups[name] == nil {
				t.Errorf("%s: setup %q is not registered", s.Name, name)
			}
		}
		exps := []run.Expect{s.Expect}
		for _, e := range s.HostExpect {
			exps = append(exps, e)
		}
		for _, e := range exps {
			for _, c := range e.Checks {
				if reg.Checks[c] == nil {
					t.Errorf("%s: check %q is not registered", s.Name, c)
				}
			}
		}
	}
}

// Every scenario that runs in replay mode has a committed, valid, credential-free tape for every
// verified host. A new scenario or host without a tape fails here, not in a nightly run.
func TestEveryReplayScenarioHasACleanTapePerHost(t *testing.T) {
	ss, _ := run.LoadAll(Scenarios())
	for _, s := range ss {
		if !s.AllowsMode(run.Replay) {
			continue
		}
		for _, h := range verified {
			if !s.AppliesTo(h) {
				continue
			}
			p := run.TapePathFor("tapes", s.Name, h)
			b, err := os.ReadFile(p)
			if err != nil {
				t.Errorf("%s: no committed tape: %v", p, err)
				continue
			}
			tp, err := tape.Read(strings.NewReader(string(b)))
			if err != nil {
				t.Errorf("%s: %v", p, err)
				continue
			}
			if tp.Header.Host != h || tp.Header.HostVersion == "" || len(tp.Exchanges) == 0 {
				t.Errorf("%s: header %+v exchanges=%d", p, tp.Header, len(tp.Exchanges))
			}
			if tape.HasCredential(string(b)) || strings.Contains(string(b), "fake-key-not-real") {
				t.Errorf("%s holds a credential-shaped string or the dummy key", p)
			}
			for _, bad := range []string{"/var/folders/", "/tmp/ctxe2e-", "/Users/"} {
				if strings.Contains(string(b), bad) {
					t.Errorf("%s leaks a machine path (%s): normalisation missed it", p, bad)
				}
			}
		}
	}
}

func TestGuardPathsCoverTheOwnersRealCtxoptimizeConfig(t *testing.T) {
	g := Registry(nil).GuardPaths("/home/x")
	if len(g) != 2 || !strings.HasSuffix(g[0], filepath.Join("ctxoptimize", "config.json")) {
		t.Fatalf("%v", g)
	}
}

// The setup hooks run the REAL ctx-optimize binary: every path it resolves must be pinned inside
// the run's root and the owner's real config must not move (tests pin host config).
func TestCompressSetupWritesOnlyInsideTheRoot(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the ctx-optimize binary")
	}
	bin := filepath.Join(t.TempDir(), "ctx-optimize")
	b := exec.Command("go", "build", "-o", bin, "github.com/muthuishere/ctx-optimize/cmd/ctx-optimize")
	if out, err := b.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	trip := host.NewTripwire(append(host.StandardGuardPaths(), Registry(nil).GuardPaths(os.Getenv("HOME"))...))
	env, err := host.NewEnv(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ad, _ := host.ByName("claude")
	reg := Registry(func() string { return bin })
	sctx := &run.SetupCtx{Env: env, Adapter: ad}
	sctx.Exec = func(extra map[string]string, argv ...string) host.Result {
		e := sctx.Env.Base()
		for k, v := range extra {
			e[k] = v
		}
		return host.Exec(context.Background(), host.Cmd{Argv: argv, Env: e, Dir: sctx.Env.Proj})
	}
	if err := reg.Setups["ctxo.compress"](context.Background(), sctx); err != nil {
		t.Fatal(err)
	}
	settings, err := os.ReadFile(filepath.Join(env.ClaudeDir, "settings.json"))
	if err != nil || !strings.Contains(string(settings), "hook post-tool") {
		t.Fatalf("the PostToolUse hook was not installed into the isolated Claude config: %v\n%s", err, settings)
	}
	if env.Extra["CTX_OPTIMIZE_STORE"] == "" || !env.Inside(env.Extra["CTX_OPTIMIZE_STORE"]) {
		t.Fatalf("store not pinned inside the root: %v", env.Extra)
	}
	if !strings.HasPrefix(env.PathEnv, filepath.Dir(bin)) {
		t.Fatal("the binary under test must lead PATH so the host's hooks run it")
	}
	if ch := trip.Changed(); len(ch) > 0 {
		t.Fatalf("the setup hook changed the owner's real config: %v", ch)
	}
	// pointer setup builds a store for the synthetic repo
	env2, _ := host.NewEnv(t.TempDir())
	sctx.Env = env2
	if err := reg.Setups["ctxo.pointer"](context.Background(), sctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(env2.Proj, ".ctxoptimize", "config.json")); err != nil {
		t.Fatalf("pointer setup did not bootstrap the synthetic repo: %v", err)
	}
	if ch := trip.Changed(); len(ch) > 0 {
		t.Fatalf("the pointer setup changed the owner's real config: %v", ch)
	}
}

// The replay-contract fallback runs only the command under test (no host binary): it belongs in
// the hermetic suite. Contracts for Codex and Copilot pin KNOWN GAPS; the day an adapter ships they
// must flip in a reviewed diff, not silently.
func TestContractsPassAgainstTheRealHookBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the ctx-optimize binary")
	}
	bin := filepath.Join(t.TempDir(), "ctx-optimize")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/muthuishere/ctx-optimize/cmd/ctx-optimize").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	trip := host.NewTripwire(append(host.StandardGuardPaths(), Registry(nil).GuardPaths(os.Getenv("HOME"))...))
	cs, err := run.LoadContracts(Contracts())
	if err != nil || len(cs) < 4 {
		t.Fatalf("%d contracts, err=%v", len(cs), err)
	}
	reg := Registry(func() string { return bin })
	for _, c := range cs {
		r := run.RunContract(context.Background(), c, run.Options{Registry: reg, TmpParent: t.TempDir()})
		if !r.Pass {
			t.Errorf("%s: %v", c.Name, r.Failures)
		}
	}
	if ch := trip.Changed(); len(ch) > 0 {
		t.Fatalf("contract replays changed the owner's real config: %v", ch)
	}
}

// Real hosts. Never from plain go test: only in the klark session ctx-optimize-test, on request.
func TestRealHostsReplay(t *testing.T) {
	if os.Getenv("CTX_E2E_REAL_HOSTS") != "1" {
		t.Skip("set CTX_E2E_REAL_HOSTS=1 (in klark session ctx-optimize-test) to launch real host binaries")
	}
	if os.Getenv("KLARK_SESSION") != "ctx-optimize-test" {
		t.Fatalf("real-host runs are allowed only in klark session ctx-optimize-test (KLARK_SESSION=%q)", os.Getenv("KLARK_SESSION"))
	}
	bin := filepath.Join(t.TempDir(), "ctx-optimize")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/muthuishere/ctx-optimize/cmd/ctx-optimize").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	var out, errb strings.Builder
	x := Extra()
	x.Registry = Registry(func() string { return bin })
	x.Flags = nil
	if code := cli.Run([]string{"run", "--mode", "replay", "--tapes", "tapes"}, &out, &errb, x); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out.String(), errb.String())
	}
	t.Log("\n" + out.String())
}
