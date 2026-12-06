package run

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
)

// recordClean records a clean tape for the bigShell scenario.
func recordClean(t *testing.T) string {
	t.Helper()
	tapes := t.TempDir()
	o := opts(t)
	o.Mode, o.TapeDir = Record, tapes
	if r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic"}, o); !r.Pass {
		t.Fatalf("record: %v", r.Failures)
	}
	return tapes
}

func replayWith(t *testing.T, tapes, egress string) Result {
	t.Helper()
	o := opts(t)
	o.Mode, o.TapeDir = Replay, tapes
	return RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic", egress: egress}, o)
}

// In strict replay, egress through the proxy (a CONNECT) fails the run.
func TestStrictReplayFailsOnProxiedEgress(t *testing.T) {
	tapes := recordClean(t)
	if r := replayWith(t, tapes, ""); !r.Pass {
		t.Fatalf("a clean replay must pass: %v", r.Failures)
	}
	r := replayWith(t, tapes, "connect")
	if r.Pass || !hasFail(r, "egress: the host tried to reach example.invalid:443 through the proxy") {
		t.Fatalf("pass=%v %v", r.Pass, r.Failures)
	}
}

// Egress that IGNORES the proxy is BLOCKED by the network sandbox (macOS): a direct request
// (--noproxy), a raw dial to a loopback listener that is not the harness's, a DNS lookup. Each
// probe runs twice: in Go (blocked; macOS does not report denials for such processes, measured)
// and through an Apple platform binary (curl / nc, whose denials macOS reports): a reported
// denial fails the strict replay. Elsewhere the run must say it is proxy-only.
func TestStrictReplayBlocksAndReportsNonProxyEgress(t *testing.T) {
	if ok, why := host.SandboxSupport(); !ok {
		t.Skip("no network sandbox here: " + why)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var accepted int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			atomic.AddInt32(&accepted, 1)
			c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	tapes := recordClean(t)
	// blocked (Go process): the probe failed inside the host
	r := replayWith(t, tapes, "noproxy,dial="+ln.Addr().String()+",dns")
	for _, want := range []string{"EGRESS-NOPROXY-ERR: true", "EGRESS-DIAL-ERR: true", "EGRESS-DNS-ERR: true"} {
		if !strings.Contains(r.StdoutTail, want) {
			t.Fatalf("not blocked: want %q in %q", want, r.StdoutTail)
		}
	}
	if !strings.HasPrefix(r.EgressGuard, "sandbox+proxy") {
		t.Fatal(r.EgressGuard)
	}
	// blocked AND reported (platform binaries): the strict replay fails, naming each target
	for _, c := range []struct{ probe, want string }{
		{"exec-noproxy", "curl: network-outbound remote:*:80"},
		{"exec-dial=" + ln.Addr().String(), "nc: network-outbound remote:*:" + port},
		{"exec-dns", "curl: network-outbound /private/var/run/mDNSResponder"},
	} {
		t.Run(strings.SplitN(c.probe, "=", 2)[0], func(t *testing.T) {
			r := replayWith(t, tapes, c.probe)
			if r.Pass || !hasFail(r, "egress: the sandbox denied "+c.want) {
				t.Fatalf("pass=%v violations=%v failures=%v", r.Pass, r.EgressViolations, r.Failures)
			}
		})
	}
	if n := atomic.LoadInt32(&accepted); n != 0 {
		t.Fatalf("a dial reached the foreign loopback listener %d time(s)", n)
	}
}

// The deny proxy not starting is a failure, never a silent unguarded run.
func TestDenyProxyStartFailureFailsTheRun(t *testing.T) {
	old := startDeny
	startDeny = func() (*proxy.Deny, error) { return nil, errors.New("port exhausted") }
	defer func() { startDeny = old }()
	r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic"}, opts(t))
	if r.Pass || !hasFail(r, "the deny proxy did not start") {
		t.Fatalf("%v", r.Failures)
	}
}

// Without a sandbox the run says it caught only proxy-respecting egress.
func TestProxyOnlyGuardIsSaid(t *testing.T) {
	old := sandboxSupport
	sandboxSupport = func() (bool, string) { return false, "test: no sandbox" }
	defer func() { sandboxSupport = old }()
	r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic"}, opts(t))
	if !r.Pass || r.EgressGuard != "proxy-only: test: no sandbox" {
		t.Fatalf("%v %q", r.Failures, r.EgressGuard)
	}
}
