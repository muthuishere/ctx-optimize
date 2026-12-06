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

// Profile is the sandbox-exec profile (exported for tests and docs).
func (s *Sandbox) Profile() string {
	var b strings.Builder
	msg := fmt.Sprintf("(with message %q)", s.Tag)
	b.WriteString("(version 1)\n(allow default)\n")
	b.WriteString("(deny network-outbound " + msg + ")\n")
	for _, p := range s.AllowPorts {
		fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%d\"))\n", p)
	}
	// local IPC over unix sockets stays allowed, except the system resolver (DNS)
	b.WriteString("(allow network-outbound (remote unix-socket))\n")
	b.WriteString("(deny network-outbound (remote unix-socket (path-literal \"/private/var/run/mDNSResponder\")) " + msg + ")\n")
	return b.String()
}
