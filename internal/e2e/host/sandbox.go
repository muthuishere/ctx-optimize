package host

import (
	"fmt"
	"strings"
)

// Sandbox confines a host process tree's NETWORK to the harness's own loopback listeners (the
// fake model and the deny proxy): no other loopback port, no remote address, no DNS. It is the
// egress detector that does not depend on the host honouring HTTP(S)_PROXY. Every violation is
// tagged with Tag so the run reads back exactly its own (Violations).
//
// macOS: sandbox-exec with a generated profile, violations read from the unified log.
// Elsewhere: unsupported (SandboxSupport says why); a run then reports its guard as
// "proxy-only", which catches only proxy-respecting egress.
type Sandbox struct {
	AllowPorts []int
	Tag        string
}

// Violation is one network access the sandbox blocked, as the guard can see it.
type Violation struct {
	Proc   string `json:"process"`
	Kind   string `json:"kind"`   // EgressLoopback | EgressRemote | EgressDNS
	Target string `json:"target"` // localhost:PORT | *:PORT | "(name not visible)" | "(not logged)"
}

// Key matches a declaration (KnownEgress.Key).
func (v Violation) Key() string { return v.Kind + " " + v.Target }

func (v Violation) String() string { return v.Proc + ": " + v.Kind + " " + v.Target }

// Profile is the sandbox-exec profile (exported for tests and docs). The last matching rule wins:
// every outbound connect is denied (message TAG), a loopback one is denied with "TAG loopback" so
// the log tells the address class apart (it hides the address itself), the harness's own ports
// are allowed, unix sockets are allowed except the resolver, denied with "TAG dns".
func (s *Sandbox) Profile() string {
	var b strings.Builder
	msg := func(suffix string) string {
		return fmt.Sprintf("(with message %q)", strings.TrimSpace(s.Tag+" "+suffix))
	}
	b.WriteString("(version 1)\n(allow default)\n")
	b.WriteString("(deny network-outbound " + msg("") + ")\n")
	b.WriteString("(deny network-outbound (remote ip \"localhost:*\") " + msg(EgressLoopback) + ")\n")
	for _, p := range s.AllowPorts {
		fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%d\"))\n", p)
	}
	// local IPC over unix sockets stays allowed, except the system resolver (DNS)
	b.WriteString("(allow network-outbound (remote unix-socket))\n")
	b.WriteString("(deny network-outbound (remote unix-socket (path-literal \"/private/var/run/mDNSResponder\")) " + msg(EgressDNS) + ")\n")
	return b.String()
}
