package run

import (
	"context"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
)

var ollama = host.KnownEgress{Kind: host.EgressLoopback, Target: "localhost:11434", Reason: "ollama discovery", MinVersion: "2.3.0", MaxVersion: "2.3.0"}

func TestEgressVerdictDeclaredAndBlockedPasses(t *testing.T) {
	known, fails, active := egressVerdict("opencode", "2.3.0", []host.KnownEgress{ollama},
		[]egressAttempt{{Key: "loopback localhost:11434", Show: "x"}, {Key: "loopback localhost:11434", Show: "x"}}, true, true, "sandbox+proxy")
	if len(fails) != 0 || len(known) != 1 || !strings.HasPrefix(known[0], "loopback localhost:11434 (blocked): ollama") || len(active) != 1 {
		t.Fatalf("known=%v fails=%v active=%v", known, fails, active)
	}
}

func TestEgressVerdictFailures(t *testing.T) {
	cases := map[string]struct {
		version    string
		attempts   []egressAttempt
		proxy, sbx bool
		want       string
	}{
		"undeclared attempt":       {"2.3.0", []egressAttempt{{Key: "loopback localhost:1234", Show: "the sandbox denied opencode: loopback localhost:1234"}}, true, true, "egress: the sandbox denied opencode: loopback localhost:1234"},
		"other port is not it":     {"2.3.0", []egressAttempt{{Key: "loopback localhost:11435", Show: "p11435"}}, true, true, "egress: p11435"},
		"remote is never declared": {"2.3.0", []egressAttempt{{Key: "remote *:11434", Show: "remote"}}, true, true, "egress: remote"},
		"stale version":            {"2.4.0", nil, true, true, "the declaration is stale"},
		"unknown version":          {"", nil, true, true, "an unknown version is installed"},
		"cannot be blocked":        {"2.3.0", nil, true, false, "cannot block it: it would get through"},
	}
	for name, c := range cases {
		_, fails, _ := egressVerdict("opencode", c.version, []host.KnownEgress{ollama}, c.attempts, c.proxy, c.sbx, "proxy-only")
		if len(fails) == 0 || !strings.Contains(strings.Join(fails, "\n"), c.want) {
			t.Errorf("%s: %v", name, fails)
		}
	}
	// a stale declaration does not excuse its attempt either
	_, fails, _ := egressVerdict("opencode", "2.4.0", []host.KnownEgress{ollama}, []egressAttempt{{Key: "loopback localhost:11434", Show: "seen"}}, true, true, "")
	if len(fails) != 2 {
		t.Fatalf("want stale + undeclared, got %v", fails)
	}
}

type badDeclAdapter struct{ fakeAdapter }

func (badDeclAdapter) KnownEgress() []host.KnownEgress {
	return []host.KnownEgress{{Kind: host.EgressLoopback, Target: "localhost:*", Reason: "wildcard", MinVersion: "0", MaxVersion: "99"}}
}

func TestInvalidDeclarationFailsScriptModeToo(t *testing.T) {
	if len(declarationErrors("x", badDeclAdapter{}.KnownEgress())) != 1 {
		t.Fatal("an invalid declaration was not reported")
	}
	r := RunOne(context.Background(), scen(t, bigShell), badDeclAdapter{fakeAdapter{wire: "anthropic"}}, opts(t))
	if r.Pass || !hasFail(r, "no wildcards") {
		t.Fatalf("script mode with an invalid declaration: pass=%v failures=%v", r.Pass, r.Failures)
	}
}

func TestUnseenKnownWarnsAcrossRuns(t *testing.T) {
	rs := []Result{
		{Host: "opencode", EgressDeclared: []string{"loopback localhost:11434", "loopback localhost:1234"}, EgressKnown: []string{"loopback localhost:11434 (blocked): r"}},
		{Host: "opencode", EgressDeclared: []string{"loopback localhost:11434", "loopback localhost:1234"}},
		{Host: "claude", Skipped: "x", EgressDeclared: []string{"proxy a:1"}},
	}
	w := UnseenKnown(rs)
	if len(w) != 1 || !strings.Contains(w[0], `"loopback localhost:1234"`) || !strings.Contains(w[0], "2 run(s)") {
		t.Fatal(w)
	}
}
