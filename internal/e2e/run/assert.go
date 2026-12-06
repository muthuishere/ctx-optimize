package run

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
)

// modelRecords are the model-call log entries, in order.
func modelRecords(recs []proxy.Record) []proxy.Record {
	var out []proxy.Record
	for _, r := range recs {
		if r.Model {
			out = append(out, r)
		}
	}
	return out
}

// finalConversation is the model request that carried the most tool results (the latest, most
// complete view of what the host sent back); ok=false when no request carried any.
func finalConversation(recs []proxy.Record) (proxy.Record, bool) {
	var best proxy.Record
	ok := false
	for _, r := range modelRecords(recs) {
		if len(r.ToolResults) > 0 && (!ok || len(r.ToolResults) >= len(best.ToolResults)) {
			best, ok = r, true
		}
	}
	return best, ok
}

// Evaluate returns the failures of the expectations against a finished run.
func Evaluate(exp Expect, recs []proxy.Record, res host.Result, hu host.HostUsage) []string {
	var fails []string
	failf := func(f string, a ...any) { fails = append(fails, fmt.Sprintf(f, a...)) }
	wantTimeout := exp.TimedOut != nil && *exp.TimedOut
	if exp.TimedOut != nil && res.TimedOut != *exp.TimedOut {
		failf("timed_out: want %t, got %t", *exp.TimedOut, res.TimedOut)
	}
	if !wantTimeout {
		want := 0
		if exp.ExitCode != nil {
			want = *exp.ExitCode
		}
		if res.TimedOut {
			failf("host timed out after %s (killed with its process group)", res.Duration.Round(100*1e6))
		} else if res.ExitCode != want {
			failf("exit code: want %d, got %d", want, res.ExitCode)
		}
	}
	models := modelRecords(recs)
	if exp.MinRequests != nil && len(models) < *exp.MinRequests {
		failf("model requests: want at least %d, got %d", *exp.MinRequests, len(models))
	}
	if exp.MaxRequests != nil && len(models) > *exp.MaxRequests {
		failf("model requests: want at most %d, got %d", *exp.MaxRequests, len(models))
	}
	if len(exp.ToolResults) > 0 {
		fin, ok := finalConversation(recs)
		for _, tr := range exp.ToolResults {
			if !ok || tr.Index >= len(fin.ToolResults) {
				got := 0
				if ok {
					got = len(fin.ToolResults)
				}
				failf("tool result %d: the model never received it (the final request carried %d)", tr.Index, got)
				continue
			}
			txt, n := fin.ToolResults[tr.Index], fin.ToolResultBytes[tr.Index]
			if tr.MinBytes != nil && n < *tr.MinBytes {
				failf("tool result %d: %d bytes, want at least %d", tr.Index, n, *tr.MinBytes)
			}
			if tr.MaxBytes != nil && n > *tr.MaxBytes {
				failf("tool result %d: %d bytes, want at most %d", tr.Index, n, *tr.MaxBytes)
			}
			for _, s := range tr.Contains {
				if !strings.Contains(txt, s) {
					failf("tool result %d (%d bytes) does not contain %q; head: %q", tr.Index, n, s, head(txt, 120))
				}
			}
			for _, s := range tr.NotContains {
				if strings.Contains(txt, s) {
					failf("tool result %d contains %q but must not", tr.Index, s)
				}
			}
			if tr.Matches != "" {
				if re, err := regexp.Compile(tr.Matches); err != nil {
					failf("tool result %d: bad regex %q: %v", tr.Index, tr.Matches, err)
				} else if !re.MatchString(txt) {
					failf("tool result %d does not match /%s/; head: %q", tr.Index, tr.Matches, head(txt, 120))
				}
			}
			if tr.Equals != "" && txt != tr.Equals {
				failf("tool result %d differs from the expected text (%d vs %d bytes)", tr.Index, len(txt), len(tr.Equals))
			}
		}
	}
	for _, bad := range exp.RequestAbsent {
		for _, m := range models {
			for _, h := range m.ProbeHits {
				if h == bad {
					failf("model request #%d carried %q but must not", m.N, head(bad, 80))
				}
			}
		}
	}
	for _, want := range exp.RequestContains {
		hit := false
		for _, m := range models {
			for _, h := range m.ProbeHits {
				if h == want {
					hit = true
				}
			}
		}
		if !hit {
			failf("no model request carried %q (the text never reached the model)", head(want, 80))
		}
	}
	switch exp.Usage {
	case "required", "if-reported":
		if !hu.Found {
			if exp.Usage == "required" {
				failf("usage: the host reported no token usage in its output")
			}
		} else if !subsetSumMatches(hu.In, scriptedIn(models)) {
			failf("usage: host reported %d input tokens, which is not a sum of the scripted per-request usage %v", hu.In, scriptedIn(models))
		}
	}
	if exp.MaxCostUSD != nil && hu.CostUSD != nil && *hu.CostUSD > *exp.MaxCostUSD {
		failf("cost: host reported $%.6f, ceiling $%.6f", *hu.CostUSD, *exp.MaxCostUSD)
	}
	return fails
}

func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func scriptedIn(models []proxy.Record) []int {
	var out []int
	for _, m := range models {
		if m.Usage != nil && m.Status == 200 {
			out = append(out, m.Usage.In)
		}
	}
	sort.Ints(out)
	return out
}

// subsetSumMatches reports whether want equals the sum of some non-empty subset of vals.
func subsetSumMatches(want int, vals []int) bool {
	if len(vals) > 20 {
		vals = vals[:20]
	}
	for mask := 1; mask < 1<<len(vals); mask++ {
		s := 0
		for i, v := range vals {
			if mask&(1<<i) != 0 {
				s += v
			}
		}
		if s == want {
			return true
		}
	}
	return false
}
