package trace

import (
	"fmt"
	"sort"
	"strings"
)

// line is one event as a short human line.
func line(e Event) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-26s %-7s", e.Type, e.Source)
	if e.Provenance == Inferred {
		b.WriteString(" (inferred)")
	}
	if e.Agent != nil && e.Agent.Role == "subagent" {
		n := e.Agent.Name
		if n == "" {
			n = e.Agent.ID
		}
		fmt.Fprintf(&b, " [sub %s]", n)
	}
	if e.Tool != "" {
		fmt.Fprintf(&b, " %s", e.Tool)
		if e.ToolKind != "" && e.ToolKind != "other" {
			fmt.Fprintf(&b, "<%s>", e.ToolKind)
		}
	}
	if e.ToolCallID != "" {
		fmt.Fprintf(&b, " id=%s", e.ToolCallID)
	}
	if n, ok := e.Attrs["e2e.request_n"]; ok && strings.HasPrefix(e.Type, "model.") {
		fmt.Fprintf(&b, " #%v", n)
	}
	if e.Model != "" && e.Type == "model.request" {
		fmt.Fprintf(&b, " model=%s", e.Model)
	}
	if e.Status != "" && e.Status != "ok" {
		fmt.Fprintf(&b, " status=%s", e.Status)
	}
	if e.Decision != "" {
		fmt.Fprintf(&b, " decision=%s", e.Decision)
	}
	if e.Input != nil {
		fmt.Fprintf(&b, " in=%dB", e.Input.Bytes)
	}
	if e.Output != nil {
		fmt.Fprintf(&b, " out=%dB", e.Output.Bytes)
		if e.Output.Width > 0 {
			fmt.Fprintf(&b, " %s %dx%d", e.Output.MediaType, e.Output.Width, e.Output.Height)
		}
	}
	for _, k := range []string{"e2e.fault", "e2e.bytes_saved", "e2e.transformed", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "e2e.cost_usd", "url.path", "server.address"} {
		if v, ok := e.Attrs[k]; ok && v != nil {
			fmt.Fprintf(&b, " %s=%v", strings.TrimPrefix(strings.TrimPrefix(k, "e2e."), "gen_ai.usage."), v)
		}
	}
	return b.String()
}

// Timeline renders one line per event: relative time, seq, then the event.
func (t *Trace) Timeline() string {
	var b strings.Builder
	fmt.Fprintf(&b, "trace %s  scenario=%s host=%s %s  mode=%s model=%s  sources=%s\n", t.Header.Schema, t.Header.Scenario, t.Header.Host, t.Header.HostVersion, t.Header.Mode, t.Header.Model, strings.Join(t.Header.Sources, ","))
	for _, e := range t.Events {
		fmt.Fprintf(&b, "%9.3fs %4d  %s\n", float64(e.MonoUs)/1e6, e.Seq, line(e))
	}
	return b.String()
}

// Tree renders the span tree: the main agent, its model turns and tool calls, subagents under the
// tool call that spawned them, each node listing its events in order.
func (t *Trace) Tree() string {
	type node struct {
		id, parent string
		evs        []Event
		kids       []string
	}
	nodes := map[string]*node{}
	var order []string
	for _, e := range t.Events {
		n := nodes[e.SpanID]
		if n == nil {
			n = &node{id: e.SpanID, parent: e.ParentSpanID}
			nodes[e.SpanID] = n
			order = append(order, e.SpanID)
		}
		if n.parent == "" {
			n.parent = e.ParentSpanID
		}
		n.evs = append(n.evs, e)
	}
	var roots []string
	for _, id := range order {
		n := nodes[id]
		if p, ok := nodes[n.parent]; ok && n.parent != id {
			p.kids = append(p.kids, id)
		} else {
			roots = append(roots, id)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s on %s (%s, model %s)\n", t.Header.Scenario, t.Header.Host, t.Header.Mode, t.Header.Model)
	seen := map[string]bool{}
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if seen[id] {
			return
		}
		seen[id] = true
		n := nodes[id]
		ind := strings.Repeat("  ", depth)
		fmt.Fprintf(&b, "%s- %s\n", ind, title(n.evs))
		for _, e := range n.evs {
			fmt.Fprintf(&b, "%s    %4d %s\n", ind, e.Seq, line(e))
		}
		kids := append([]string(nil), n.kids...)
		sort.SliceStable(kids, func(i, j int) bool { return nodes[kids[i]].evs[0].Seq < nodes[kids[j]].evs[0].Seq })
		for _, k := range kids {
			walk(k, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	return b.String()
}

func title(evs []Event) string {
	e := evs[0]
	switch {
	case e.ToolCallID != "":
		tool := ""
		for _, x := range evs {
			if x.Tool != "" {
				tool = x.Tool
				break
			}
		}
		return "tool " + tool + " " + e.ToolCallID
	case strings.HasPrefix(e.Type, "model."):
		return fmt.Sprintf("model turn #%v", e.Attrs["e2e.request_n"])
	case e.Agent != nil && e.Agent.Role == "subagent":
		n := e.Agent.Name
		if n == "" {
			n = e.Agent.ID
		}
		return "subagent " + n
	}
	return "agent main"
}
