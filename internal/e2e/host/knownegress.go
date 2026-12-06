package host

import (
	"fmt"
	"strconv"
	"strings"
)

// Egress kinds: what the guard can see of an attempt.
const (
	// EgressProxy: a request the deny proxy refused; the target is the exact host:port the host asked for.
	EgressProxy = "proxy"
	// EgressLoopback: a loopback connect the sandbox blocked; the target is localhost:PORT (the
	// sandbox tags loopback denials apart, so the address class is exact; the log hides the address).
	EgressLoopback = "loopback"
	// EgressRemote: a non-loopback connect the sandbox blocked. The macOS log hides the address
	// ("*:PORT"), so no remote attempt can be named exactly, and none can be declared.
	EgressRemote = "remote"
	// EgressDNS: a lookup the sandbox blocked at the resolver socket. The name is not visible, so
	// a DNS attempt cannot be declared either.
	EgressDNS = "dns"
)

// KnownEgress declares ONE egress attempt a host was measured to make. Declaring it does not
// allow it: the guard must still block it, and the run lists it as "known, blocked". It matches
// an observed attempt by kind and EXACT target (no wildcards, no port ranges), and only while the
// installed host version is inside [MinVersion, MaxVersion]; outside that range the declaration is
// stale and the cell fails until someone re-measures.
type KnownEgress struct {
	Kind       string `json:"kind"`        // EgressProxy | EgressLoopback
	Target     string `json:"target"`      // host:port (proxy) or localhost:PORT (loopback)
	Reason     string `json:"reason"`      // why the host makes it and how it was measured
	MinVersion string `json:"min_version"` // inclusive
	MaxVersion string `json:"max_version"` // inclusive
}

// KnownEgresser is implemented by an adapter whose host makes measured, blocked attempts.
type KnownEgresser interface{ KnownEgress() []KnownEgress }

// KnownEgressOf returns an adapter's declarations (none when it declares nothing).
func KnownEgressOf(a Adapter) []KnownEgress {
	if k, ok := a.(KnownEgresser); ok {
		return k.KnownEgress()
	}
	return nil
}

// Key is how an attempt and a declaration are matched: "kind target".
func (k KnownEgress) Key() string { return k.Kind + " " + k.Target }

// Validate rejects anything that is not one exact, observable destination with a reason and a
// version range.
func (k KnownEgress) Validate() error {
	if strings.ContainsAny(k.Target, "*?[]{} ") {
		return fmt.Errorf("known egress %q: no wildcards", k.Key())
	}
	host, port, ok := strings.Cut(k.Target, ":")
	n, err := strconv.Atoi(port)
	if !ok || err != nil || n < 1 || n > 65535 || strings.Contains(port, "-") {
		return fmt.Errorf("known egress %q: the target must be host:PORT with one port", k.Key())
	}
	switch k.Kind {
	case EgressProxy:
		if host == "" {
			return fmt.Errorf("known egress %q: no host", k.Key())
		}
	case EgressLoopback:
		if host != "localhost" {
			return fmt.Errorf("known egress %q: a loopback target is localhost:PORT", k.Key())
		}
	case EgressRemote, EgressDNS:
		return fmt.Errorf("known egress %q: the guard cannot see a %s attempt's destination, so it cannot be declared", k.Key(), k.Kind)
	default:
		return fmt.Errorf("known egress %q: unknown kind", k.Key())
	}
	if strings.TrimSpace(k.Reason) == "" {
		return fmt.Errorf("known egress %q: no reason", k.Key())
	}
	c, ok := CompareVersions(k.MinVersion, k.MaxVersion)
	if !ok || c > 0 {
		return fmt.Errorf("known egress %q: version range %q..%q is not valid", k.Key(), k.MinVersion, k.MaxVersion)
	}
	return nil
}

// Covers reports whether the installed version is inside the declared range.
func (k KnownEgress) Covers(version string) bool {
	lo, ok1 := CompareVersions(k.MinVersion, version)
	hi, ok2 := CompareVersions(version, k.MaxVersion)
	return ok1 && ok2 && lo <= 0 && hi <= 0
}

// CompareVersions compares dotted numeric versions ("2.3.0" < "2.10.0"); ok is false when either
// is not one.
func CompareVersions(a, b string) (int, bool) {
	pa, ok1 := parseVersion(a)
	pb, ok2 := parseVersion(b)
	if !ok1 || !ok2 {
		return 0, false
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := 0, 0
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(v string) ([]int, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if v == "" {
		return nil, false
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}
