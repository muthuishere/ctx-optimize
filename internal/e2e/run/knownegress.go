package run

import (
	"fmt"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
)

// egressAttempt is one blocked attempt as the guard saw it.
type egressAttempt struct {
	Key  string // "kind target", matched exactly against host.KnownEgress.Key
	Show string // for the failure text
}

// egressVerdict sorts the run's blocked attempts against the adapter's declarations:
//   - known: declared, inside its version range, and blocked (an attempt only reaches this list
//     because the proxy refused it or the sandbox denied it);
//   - failures: an attempt not declared; a declaration whose version range does not cover the
//     installed version (stale: re-measure); a declaration this run's guard cannot block (it
//     would get through) (an invalid declaration is skipped here: declarationErrors fails it in
//     every mode);
//   - active: the declarations that apply to this version (for the "never seen" warning).
func egressVerdict(hostName, version string, declared []host.KnownEgress, attempts []egressAttempt, haveProxy, haveSandbox bool, guard string) (known, failures, active []string) {
	byKey := map[string]host.KnownEgress{}
	for _, d := range declared {
		if d.Validate() != nil { // reported in every mode by declarationErrors
			continue
		}
		if !d.Covers(version) {
			failures = append(failures, fmt.Sprintf("egress: %s declares %q for versions %s..%s, but %s is installed: the declaration is stale; re-measure under the guard and update it", hostName, d.Key(), d.MinVersion, d.MaxVersion, orUnknown(version)))
			continue
		}
		if (d.Kind == host.EgressProxy && !haveProxy) || (d.Kind == host.EgressLoopback && !haveSandbox) {
			failures = append(failures, fmt.Sprintf("egress: %s is known to attempt %q, and this run's guard (%s) cannot block it: it would get through", hostName, d.Key(), guard))
			continue
		}
		byKey[d.Key()] = d
		active = append(active, d.Key())
	}
	seen := map[string]bool{}
	for _, a := range attempts {
		d, ok := byKey[a.Key]
		if !ok {
			failures = append(failures, "egress: "+a.Show)
			continue
		}
		if !seen[a.Key] {
			seen[a.Key] = true
			known = append(known, a.Key+" (blocked): "+d.Reason)
		}
	}
	sort.Strings(known)
	sort.Strings(active)
	return known, failures, active
}

// declarationErrors fails a run in EVERY mode (not only strict replay) when an adapter's
// known-egress declaration is not valid: a bad declaration is a code defect, not a run outcome.
func declarationErrors(hostName string, declared []host.KnownEgress) []string {
	var out []string
	for _, d := range declared {
		if err := d.Validate(); err != nil {
			out = append(out, "egress: "+hostName+": "+err.Error())
		}
	}
	return out
}

func orUnknown(v string) string {
	if v == "" {
		return "an unknown version"
	}
	return v
}

// UnseenKnown warns, per host, about a declaration that applied to its runs here but that none of
// them saw. A warning only: detection on macOS is partial, so one quiet run proves nothing; a
// declaration that stays unseen should be re-measured and dropped.
func UnseenKnown(rs []Result) []string {
	type agg struct {
		runs   int
		active map[string]bool
		seen   map[string]bool
	}
	by := map[string]*agg{}
	var hosts []string
	for _, r := range rs {
		if r.Skipped != "" || len(r.EgressDeclared) == 0 {
			continue
		}
		a := by[r.Host]
		if a == nil {
			a = &agg{active: map[string]bool{}, seen: map[string]bool{}}
			by[r.Host] = a
			hosts = append(hosts, r.Host)
		}
		a.runs++
		for _, k := range r.EgressDeclared {
			a.active[k] = true
		}
		for _, k := range r.EgressKnown {
			key, _, _ := strings.Cut(k, " (blocked)")
			a.seen[key] = true
		}
	}
	sort.Strings(hosts)
	var out []string
	for _, h := range hosts {
		a := by[h]
		var keys []string
		for k := range a.active {
			if !a.seen[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, fmt.Sprintf("warning: %s declares known egress %q, but none of its %d run(s) here saw it (detection is partial; if it stays unseen, re-measure and drop it)", h, k, a.runs))
		}
	}
	return out
}
