package trace

import (
	"fmt"
	"strings"
)

// Match selects events. Empty fields match anything. Type may end in "*" (a prefix).
type Match struct {
	Type       string `json:"type,omitempty"`
	Source     string `json:"source,omitempty"`
	Provenance string `json:"provenance,omitempty"`
	Tool       string `json:"tool,omitempty"`
	ToolKind   string `json:"tool_kind,omitempty"`
	AgentRole  string `json:"agent_role,omitempty"` // main | subagent
	AgentName  string `json:"agent_name,omitempty"`
	Status     string `json:"status,omitempty"`
	Decision   string `json:"decision,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	// Contains must appear in the payload preview (output, else input).
	Contains string `json:"contains,omitempty"`
	// HasParent requires the event's agent to name the tool call that spawned it (nesting).
	HasParent bool `json:"has_parent,omitempty"`
	MinBytes  *int `json:"min_bytes,omitempty"` // on the output payload (input when no output)
	MaxBytes  *int `json:"max_bytes,omitempty"`
	// Attr requires attributes to equal these values (compared as text).
	Attr map[string]string `json:"attr,omitempty"`
	// Min is the least number of matching events (Require; default 1). Max caps it (0 = no cap).
	Min int `json:"min,omitempty"`
	Max int `json:"max,omitempty"`
}

// Expect are the trace assertions of a scenario (for one host).
type Expect struct {
	// Require: each must match at least Min (default 1) and at most Max events.
	Require []Match `json:"require,omitempty"`
	// Forbid: none may match any event.
	Forbid []Match `json:"forbid,omitempty"`
	// Sequence must match events in this order (other events may come between).
	Sequence []Match `json:"sequence,omitempty"`
	// NoUnexpectedTools: every tool call a host source (native, hook) reports executing carries
	// the id of a call the model asked for (hosts without ids: the counts per tool kind must agree),
	// and every non-side call the model asked for was delivered back.
	NoUnexpectedTools bool `json:"no_unexpected_tools,omitempty"`
	// Sources must each have contributed at least one event (e.g. "native", "hook").
	Sources []string `json:"sources,omitempty"` // these sources must have contributed events
}

func (m Match) String() string {
	var p []string
	add := func(k, v string) {
		if v != "" {
			p = append(p, k+"="+v)
		}
	}
	add("type", m.Type)
	add("source", m.Source)
	add("provenance", m.Provenance)
	add("tool", m.Tool)
	add("tool_kind", m.ToolKind)
	add("agent_role", m.AgentRole)
	add("agent_name", m.AgentName)
	add("status", m.Status)
	add("decision", m.Decision)
	add("media_type", m.MediaType)
	for k, v := range m.Attr {
		add(k, v)
	}
	return "{" + strings.Join(p, " ") + "}"
}

// Matches reports whether an event satisfies m.
func (m Match) Matches(e Event) bool {
	if m.Type != "" {
		if strings.HasSuffix(m.Type, "*") {
			if !strings.HasPrefix(e.Type, strings.TrimSuffix(m.Type, "*")) {
				return false
			}
		} else if e.Type != m.Type {
			return false
		}
	}
	eq := func(want, got string) bool { return want == "" || strings.EqualFold(want, got) }
	role, name := "main", ""
	if e.Agent != nil {
		if e.Agent.Role != "" {
			role = e.Agent.Role
		}
		name = e.Agent.Name
	}
	if !eq(m.Source, e.Source) || !eq(m.Provenance, e.Provenance) || !eq(m.Tool, e.Tool) || !eq(m.ToolKind, e.ToolKind) ||
		!eq(m.AgentRole, role) || !eq(m.AgentName, name) || !eq(m.Status, e.Status) || !eq(m.Decision, e.Decision) {
		return false
	}
	if m.HasParent && (e.Agent == nil || e.Agent.Parent == "") {
		return false
	}
	p := e.Output
	if p == nil {
		p = e.Input
	}
	if m.MediaType != "" && (p == nil || !strings.EqualFold(p.MediaType, m.MediaType)) {
		return false
	}
	if m.Contains != "" && (p == nil || !strings.Contains(p.Preview, m.Contains)) {
		return false
	}
	if m.MinBytes != nil && (p == nil || p.Bytes < *m.MinBytes) {
		return false
	}
	if m.MaxBytes != nil && (p == nil || p.Bytes > *m.MaxBytes) {
		return false
	}
	for k, v := range m.Attr {
		if fmt.Sprint(e.Attrs[k]) != v {
			return false
		}
	}
	return true
}

// Check evaluates the assertions and returns the failures.
func Check(t *Trace, x Expect) []string {
	var fails []string
	for _, m := range x.Require {
		n := 0
		for _, e := range t.Events {
			if m.Matches(e) {
				n++
			}
		}
		min := m.Min
		if min == 0 {
			min = 1
		}
		if n < min {
			fails = append(fails, fmt.Sprintf("trace: expected at least %d event(s) %s, found %d", min, m, n))
		}
		if m.Max > 0 && n > m.Max {
			fails = append(fails, fmt.Sprintf("trace: expected at most %d event(s) %s, found %d", m.Max, m, n))
		}
	}
	for _, m := range x.Forbid {
		for _, e := range t.Events {
			if m.Matches(e) {
				fails = append(fails, fmt.Sprintf("trace: forbidden event %s at seq %d (%s)", m, e.Seq, e.Type))
				break
			}
		}
	}
	if len(x.Sequence) > 0 {
		i := 0
		for _, e := range t.Events {
			if i < len(x.Sequence) && x.Sequence[i].Matches(e) {
				i++
			}
		}
		if i < len(x.Sequence) {
			fails = append(fails, fmt.Sprintf("trace: sequence broken at step %d: no %s after the earlier steps", i, x.Sequence[i]))
		}
	}
	for _, s := range x.Sources {
		found := false
		for _, h := range t.Header.Sources {
			found = found || h == s
		}
		if !found {
			fails = append(fails, fmt.Sprintf("trace: source %q contributed no events (sources: %v)", s, t.Header.Sources))
		}
	}
	if x.NoUnexpectedTools {
		fails = append(fails, unexpectedTools(t)...)
	}
	fails = append(fails, Mislabeled(t)...)
	return fails
}

// MustProvenance is the only provenance an event can honestly carry ("" = either):
//   - inferred: what only reconcile derives (correlations, output transformed, image compared) and
//     any subagent lifecycle event attributed to the model wire, which never shows a subagent start;
//   - observed: what a source records directly (anything from native output, a hook or the audit
//     log; the wire's own requests, responses, calls, deliveries, images and HTTP; the harness's
//     process lifecycle, fixtures and egress denials).
func MustProvenance(e Event) string {
	switch e.Type {
	case "tool.output.transformed", "image.compare", "tool.correlated":
		return Inferred
	}
	if strings.HasPrefix(e.Type, "subagent.") && e.Source == SrcProxy {
		return Inferred
	}
	switch e.Source {
	case SrcNative, SrcHook, SrcAudit:
		return Observed
	}
	switch e.Type {
	case "model.request", "model.response", "tool.call.requested", "tool.result.delivered", "net.http", "image.delivered",
		"image.fixture", "fixture", "agent.process.start", "agent.process.end", "net.egress.denied":
		return Observed
	}
	return ""
}

// Mislabeled lists every event whose provenance is not the one its type and source allow, both
// ways (an inference marked observed, an observation marked inferred).
func Mislabeled(t *Trace) []string {
	var fails []string
	for _, e := range t.Events {
		if want := MustProvenance(e); want != "" && e.Provenance != want {
			fails = append(fails, fmt.Sprintf("trace: %s from %s at seq %d is marked %s; it can only be %s", e.Type, e.Source, e.Seq, e.Provenance, want))
		}
	}
	return fails
}

func unexpectedTools(t *Trace) []string {
	var fails []string
	requested := map[string]Event{}
	kinds := map[string]int{}
	delivered := map[string]bool{}
	for _, e := range t.Events {
		switch {
		case e.Type == "tool.call.requested":
			if side, _ := e.Attrs["e2e.side_call"].(bool); side {
				continue
			}
			requested[e.ToolCallID] = e
			kinds[e.ToolKind]++
		case e.Type == "tool.result.delivered":
			delivered[e.ToolCallID] = true
		}
	}
	executed := map[string]int{}
	anyID := false
	for _, e := range t.Events {
		if e.Type != "tool.call" && e.Type != "hook.pre_tool" {
			continue
		}
		if e.Source == SrcProxy {
			continue
		}
		if e.ToolCallID != "" {
			anyID = true
			if _, ok := requested[e.ToolCallID]; !ok {
				fails = append(fails, fmt.Sprintf("trace: unexpected tool call: %s reported %s id=%s that the model never asked for", e.Source, e.Tool, e.ToolCallID))
			}
		} else if e.Type == "tool.call" {
			executed[e.ToolKind]++
		}
	}
	if !anyID && len(executed) > 0 {
		for k, n := range executed {
			if n > kinds[k] {
				fails = append(fails, fmt.Sprintf("trace: unexpected tool call: the host ran %d %s tool(s), the model asked for %d", n, k, kinds[k]))
			}
		}
	}
	for id, e := range requested {
		if !delivered[id] {
			fails = append(fails, fmt.Sprintf("trace: the model asked for %s id=%s but its result never reached the model", e.Tool, id))
		}
	}
	return fails
}
