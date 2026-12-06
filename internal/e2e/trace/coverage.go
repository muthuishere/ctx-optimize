package trace

import (
	"fmt"
	"sort"
	"strings"
)

// Categories are the coverage rows, in report order.
var Categories = []string{
	"lifecycle", "process", "user.prompt", "assistant.message", "model.request", "model.usage", "cost",
	"tool.call", "tool.result", "tool.ids", "hook.pre", "hook.post", "tool.error", "decision",
	"subagent", "parallel", "image", "output.transformed", "compression", "network", "fault",
}

// categoriesOf says which coverage rows an event counts for.
func categoriesOf(e Event) []string {
	var c []string
	t := e.Type
	switch {
	case t == "agent.start" || t == "agent.end" || t == "hook.session_start" || t == "hook.session_end" || t == "hook.stop":
		c = append(c, "lifecycle")
	case t == "agent.process.start" || t == "agent.process.end": // the runner sees the process, not the agent
		c = append(c, "process")
	case t == "prompt.user" || t == "hook.user_prompt":
		c = append(c, "user.prompt")
	case t == "assistant.message":
		c = append(c, "assistant.message")
	case t == "model.request":
		c = append(c, "model.request")
	case t == "tool.call" || t == "tool.call.requested":
		c = append(c, "tool.call")
	case t == "tool.result" || t == "tool.result.delivered":
		c = append(c, "tool.result")
	case t == "hook.pre_tool":
		c = append(c, "hook.pre", "tool.call")
	case t == "hook.post_tool" || t == "hook.post_tool_failure":
		c = append(c, "hook.post", "tool.result")
	case strings.HasPrefix(t, "subagent."):
		c = append(c, "subagent")
	case t == "image.delivered" || t == "image.compare": // image.fixture is the harness's own input, never coverage
		c = append(c, "image")
	case t == "tool.output.transformed":
		c = append(c, "output.transformed")
	case strings.HasPrefix(t, "compress."):
		c = append(c, "compression")
	case t == "net.http" || t == "net.egress.denied":
		c = append(c, "network")
	}
	if e.Agent != nil && e.Agent.Role == "subagent" && !strings.HasPrefix(t, "subagent.") {
		c = append(c, "subagent")
	}
	if e.ToolCallID != "" && (strings.HasPrefix(t, "tool.") || strings.HasPrefix(t, "hook.")) && t != "tool.correlated" {
		c = append(c, "tool.ids")
	}
	if (e.Status == "error" || e.Status == "failed") && (strings.HasPrefix(t, "tool.") || strings.HasPrefix(t, "hook.post")) {
		c = append(c, "tool.error")
	}
	if (e.Decision != "" && (e.ToolCallID != "" || e.Tool != "")) || t == "hook.pre_tool" || t == "hook.permission_denied" { // tool decisions only, not the egress guard's
		c = append(c, "decision")
	}
	if _, ok := e.Attrs["gen_ai.usage.input_tokens"]; ok {
		c = append(c, "model.usage")
	}
	if _, ok := e.Attrs["e2e.cost_usd"]; ok {
		c = append(c, "cost")
	}
	if w, ok := num(e.Attrs["e2e.parallel_width"]); ok && w > 1 {
		c = append(c, "parallel")
	}
	if _, ok := e.Attrs["e2e.fault"]; ok {
		c = append(c, "fault")
	}
	return c
}

// Coverage maps each category to the sources that showed it: "proxy", "native", "hook",
// "audit", "harness", with "~" prefixed for an inferred-only row (e.g. "~proxy").
func (t *Trace) Coverage() map[string][]string {
	obs := map[string]map[string]bool{}
	inf := map[string]map[string]bool{}
	for _, e := range t.Events {
		for _, c := range categoriesOf(e) {
			m := obs
			if e.Provenance == Inferred {
				m = inf
			}
			if m[c] == nil {
				m[c] = map[string]bool{}
			}
			m[c][e.Source] = true
		}
	}
	out := map[string][]string{}
	for _, c := range Categories {
		var s []string
		for src := range obs[c] {
			s = append(s, src)
		}
		for src := range inf[c] {
			if !obs[c][src] {
				s = append(s, "~"+src)
			}
		}
		sort.Strings(s)
		if len(s) > 0 {
			out[c] = s
		}
	}
	return out
}

// Column is one host's column in a coverage matrix: the merged coverage of its traces, or a
// reason the host could not run at all.
type Column struct {
	Host        string
	Unsupported string              // the whole host: why (e.g. a login gate)
	Cells       map[string][]string // category -> sources
	NoSource    map[string]string   // category -> why no source can show it on this host
}

// Merge adds a trace's coverage to the column.
func (c *Column) Merge(t *Trace) {
	if c.Cells == nil {
		c.Cells = map[string][]string{}
	}
	for k, v := range t.Coverage() {
		set := map[string]bool{}
		for _, s := range c.Cells[k] {
			set[s] = true
		}
		for _, s := range v {
			if strings.HasPrefix(s, "~") && set[s[1:]] {
				continue
			}
			set[s] = true
		}
		for s := range set { // an observed source supersedes the inferred one
			if !strings.HasPrefix(s, "~") && set["~"+s] {
				delete(set, "~"+s)
			}
		}
		var out []string
		for s := range set {
			out = append(out, s)
		}
		sort.Strings(out)
		c.Cells[k] = out
	}
}

// Matrix renders a markdown table: rows are categories, columns hosts. A cell lists the sources
// that showed the category ("observed: proxy+native"), "inferred: proxy" when only derived, or
// "unsupported" with the reason when no source on that host can show it.
func Matrix(cols []Column) string {
	var b strings.Builder
	b.WriteString("Every column is a LIVE host binary against a MOCK model (the scripted simulator or a tape), dummy keys, isolated HOME.\n" +
		"observed: a source showed it (proxy = the model wire, native = the host's own JSON output, hook = a payload the host gave a recording hook, audit = ctx-optimize's audit log, harness = the runner). " +
		"inferred: only derived from observed events. unsupported: no source on that host can show it (reason given). not seen: no run produced it.\n\n")
	b.WriteString("| category |")
	for _, c := range cols {
		fmt.Fprintf(&b, " %s |", c.Host)
	}
	b.WriteString("\n|---|")
	for range cols {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	for _, cat := range Categories {
		fmt.Fprintf(&b, "| %s |", cat)
		for _, c := range cols {
			fmt.Fprintf(&b, " %s |", cell(c, cat))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func cell(c Column, cat string) string {
	if c.Unsupported != "" {
		return "unsupported"
	}
	srcs := c.Cells[cat]
	var obs, inf []string
	for _, s := range srcs {
		if strings.HasPrefix(s, "~") {
			inf = append(inf, s[1:])
		} else {
			obs = append(obs, s)
		}
	}
	switch {
	case len(obs) > 0:
		return "observed: " + strings.Join(obs, "+")
	case len(inf) > 0:
		return "inferred: " + strings.Join(inf, "+")
	}
	if why := c.NoSource[cat]; why != "" {
		return "unsupported (" + why + ")"
	}
	return "not seen"
}
