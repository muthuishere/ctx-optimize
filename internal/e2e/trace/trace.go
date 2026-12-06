// Package trace is the observable execution trace of one run: ONE versioned, normalised event
// envelope (e2e.trace/v1) built from several instrumentation sources (the model proxy, the host's
// own structured output, recorded hook payloads, project sources such as an audit log, and the
// harness) and reconciled by correlation ids (tool-call id, model request number, subagent parent).
//
// Envelope design follows the Orca Trace Format v0 by Continuum AI (OrcaReplay,
// https://github.com/Continuum-AI-Corp/OrcaReplay, spec/orca-trace-v0.md, licensed CC BY 4.0):
// a dense seq, wall ts plus monotonic mono_us, type, actor, a causes DAG, scalar attrs, payloads by
// size and hash, and a redacted list that names what was removed, never the material. No spec text
// or code is copied. Attribute names follow the OpenTelemetry GenAI semantic conventions (gen_ai.*).
// Each event says where it came from (source) and whether it was seen or derived (provenance):
// nothing a source did not show is reported as observed.
package trace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
)

// Schema is the trace schema version.
const Schema = "e2e.trace/v1"

// Provenance values.
const (
	Observed = "observed" // a source showed it
	Inferred = "inferred" // derived from observed events (a comparison, a correlation)
)

// Source values.
const (
	SrcProxy   = "proxy"   // the model wire, observed at the fake model
	SrcNative  = "native"  // the host's own structured output (stream-json, --json, ...)
	SrcHook    = "hook"    // a payload the host handed to a recording hook
	SrcAudit   = "audit"   // a project source (ctx-optimize's audit log)
	SrcHarness = "harness" // the runner itself (process, egress guard, tripwire)
)

// Agent says which agent an event belongs to.
type Agent struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Role string `json:"role,omitempty"` // main | subagent
	// Parent is the tool-call id that spawned a subagent.
	Parent         string `json:"parent_tool_call_id,omitempty"`
	RequestedType  string `json:"requested_type,omitempty"`
	RequestedModel string `json:"requested_model,omitempty"`
	ActualModel    string `json:"actual_model,omitempty"`
}

// Payload describes content by size and hash with a bounded, normalised, sanitised preview.
type Payload struct {
	Bytes     int    `json:"bytes"`
	SHA256    string `json:"sha256,omitempty"`
	Preview   string `json:"preview,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
}

// Event is one trace event.
type Event struct {
	Seq          int            `json:"seq"`
	EventID      string         `json:"event_id"`
	TS           string         `json:"ts,omitempty"`
	MonoUs       int64          `json:"mono_us"`
	Type         string         `json:"type"`
	Actor        string         `json:"actor"`
	Source       string         `json:"source"`
	Provenance   string         `json:"provenance"`
	TraceID      string         `json:"trace_id"`
	SpanID       string         `json:"span_id,omitempty"`
	ParentSpanID string         `json:"parent_span_id,omitempty"`
	SessionID    string         `json:"session_id,omitempty"`
	Causes       []int          `json:"causes,omitempty"`
	Agent        *Agent         `json:"agent,omitempty"`
	Model        string         `json:"model,omitempty"`
	Provider     string         `json:"provider,omitempty"`
	ToolCallID   string         `json:"tool_call_id,omitempty"`
	Tool         string         `json:"tool,omitempty"`
	ToolKind     string         `json:"tool_kind,omitempty"`
	Status       string         `json:"status,omitempty"`
	Decision     string         `json:"decision,omitempty"`
	DurationMs   *int64         `json:"duration_ms,omitempty"`
	Attrs        map[string]any `json:"attrs,omitempty"`
	Input        *Payload       `json:"input,omitempty"`
	Output       *Payload       `json:"output,omitempty"`
	Redacted     []string       `json:"redacted,omitempty"`

	at    int64 // unix microseconds, 0 = unknown (ordering only)
	order int
	span  string // span key before hashing
	pspan string
}

// Header is the first line of a trace file.
type Header struct {
	Kind        string   `json:"kind"` // "header"
	Schema      string   `json:"schema"`
	RunID       string   `json:"run_id"`
	TraceID     string   `json:"trace_id"`
	Scenario    string   `json:"scenario"`
	Host        string   `json:"host"`
	HostVersion string   `json:"host_version,omitempty"`
	Mode        string   `json:"mode"`       // script | record | replay
	Model       string   `json:"model_mode"` // always "mock": the model is the scripted simulator or a tape
	StartedAt   string   `json:"started_at"`
	Sources     []string `json:"sources"`
	Attribution string   `json:"attribution"`
}

// Trace is a header and its ordered events.
type Trace struct {
	Header Header
	Events []Event
}

// Builder collects events from several sources and orders, links and numbers them.
type Builder struct {
	h      Header
	start  time.Time
	norm   *tape.Normalizer
	evs    []Event
	lastAt map[string]int64
	// callInput keeps the full arguments of the calls the model asked for (reconcile reads a
	// subagent call's prompt to tie it to the conversation it started).
	callInput map[string]string
	// rawOut keeps the first 4 KiB of each tool call's raw output (unnormalised, never written):
	// reconcile reads a subagent's id in the result of the call that spawned it.
	rawOut   map[string]string
	fixtures []Payload
}

// NewBuilder starts a trace for one run.
func NewBuilder(scenario, host, hostVersion, mode string, start time.Time, norm *tape.Normalizer) *Builder {
	run := "run_" + hash(fmt.Sprintf("%s|%s|%d", scenario, host, start.UnixNano()))[:16]
	return &Builder{start: start, norm: norm, lastAt: map[string]int64{}, callInput: map[string]string{}, rawOut: map[string]string{}, h: Header{
		Kind: "header", Schema: Schema, RunID: run, TraceID: hash(run)[:32], Scenario: scenario, Host: host,
		HostVersion: hostVersion, Mode: mode, Model: "mock", StartedAt: start.UTC().Format(time.RFC3339Nano),
		Attribution: "envelope after the Orca Trace Format v0 (OrcaReplay, CC BY 4.0); attributes after OpenTelemetry GenAI semantic conventions",
	}}
}

// Add appends an event seen at time at (zero = unknown: it keeps its place after the previous
// event of the same source).
func (b *Builder) Add(e Event, at time.Time) {
	if e.Provenance == "" {
		e.Provenance = Observed
	}
	us := int64(0)
	if !at.IsZero() {
		us = at.UnixMicro()
	}
	if us == 0 {
		us = b.lastAt[e.Source]
	} else {
		b.lastAt[e.Source] = us
	}
	if us == 0 { // the source printed no time for this event (or any before it): place it after
		us = -1 // every timed event, in the source's own order, and say so
		if e.Attrs == nil {
			e.Attrs = map[string]any{}
		}
		e.Attrs["e2e.time"] = "unknown: the source prints no timestamp; placed after the timed events in source order"
	}
	e.at = us
	e.order = len(b.evs)
	b.evs = append(b.evs, e)
}

// keepRaw remembers a call's raw output for reconcile (bounded; never written to the trace).
func (b *Builder) keepRaw(id, text string) {
	if id == "" || text == "" {
		return
	}
	if len(text) > 4096 {
		text = text[:4096]
	}
	if _, ok := b.rawOut[id]; !ok {
		b.rawOut[id] = text
	}
}

// Payload builds a bounded, normalised payload. Credential-shaped text is never previewed.
func (b *Builder) Payload(text string, maxPreview int) (*Payload, []string) {
	p := &Payload{Bytes: len(text), SHA256: hash(text)}
	if maxPreview <= 0 {
		return p, nil
	}
	if tape.HasCredential(text) {
		p.Preview = "[withheld: credential-shaped text]"
		return p, []string{"credential-shaped text in payload"}
	}
	pv := text
	if b.norm != nil {
		pv = b.norm.Apply(text)
	}
	if len(pv) > maxPreview {
		pv, p.Truncated = pv[:maxPreview], true
	}
	p.Preview = pv
	return p, nil
}

// Build orders, links and numbers the events.
func (b *Builder) Build() *Trace {
	b.reconcile()
	evs := append([]Event(nil), b.evs...)
	end := b.start.UnixMicro()
	for _, e := range evs {
		if e.at > end {
			end = e.at
		}
	}
	for i := range evs {
		if evs[i].at < 0 {
			evs[i].at = end
		}
	}
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].at != evs[j].at {
			return evs[i].at < evs[j].at
		}
		return evs[i].order < evs[j].order
	})
	srcs := map[string]bool{}
	firstOf := map[string]int{} // "call:<id>" -> seq of its first tool.call; "model:<n>" -> request seq
	for i := range evs {
		e := &evs[i]
		e.Seq = i
		e.EventID = fmt.Sprintf("%s-%04d", b.h.RunID, i)
		e.TraceID = b.h.TraceID
		e.MonoUs = e.at - b.start.UnixMicro()
		if e.MonoUs < 0 {
			e.MonoUs = 0
		}
		e.TS = time.UnixMicro(e.at).UTC().Format(time.RFC3339Nano)
		srcs[e.Source] = true
		b.link(e, firstOf)
	}
	for s := range srcs {
		b.h.Sources = append(b.h.Sources, s)
	}
	sort.Strings(b.h.Sources)
	return &Trace{Header: b.h, Events: evs}
}

// link sets span ids (deterministic hashes of correlation keys) and causes.
func (b *Builder) link(e *Event, firstOf map[string]int) {
	agentKey := "agent:main"
	if e.Agent != nil && e.Agent.Role == "subagent" {
		agentKey = "agent:sub:id:" + e.Agent.ID
		if e.Agent.Parent != "" { // one span per spawning call, whichever source reported it
			agentKey = "agent:sub:" + e.Agent.Parent
		}
	}
	switch {
	case e.ToolCallID != "":
		e.span, e.pspan = "tool:"+e.ToolCallID, agentKey
		k := "call:" + e.ToolCallID
		if first, ok := firstOf[k]; ok {
			e.Causes = []int{first}
		} else {
			firstOf[k] = e.Seq
		}
	case strings.HasPrefix(e.Type, "model."):
		n := fmt.Sprint(e.Attrs["e2e.request_n"])
		e.span, e.pspan = "model:"+n, agentKey
		k := "model:" + n
		if first, ok := firstOf[k]; ok {
			e.Causes = []int{first}
		} else {
			firstOf[k] = e.Seq
		}
	case strings.HasPrefix(e.Type, "subagent."):
		e.span = agentKey
		if e.Agent != nil && e.Agent.Parent != "" {
			e.pspan = "tool:" + e.Agent.Parent
		} else {
			e.pspan = "agent:main"
		}
	default:
		e.span, e.pspan = agentKey, ""
		if agentKey != "agent:main" && e.Agent != nil && e.Agent.Parent != "" {
			e.pspan = "tool:" + e.Agent.Parent
		}
	}
	e.SpanID = hash(b.h.TraceID + e.span)[:16]
	if e.pspan != "" {
		e.ParentSpanID = hash(b.h.TraceID + e.pspan)[:16]
	}
}

// WriteJSONL writes the header line then one event per line.
func (t *Trace) WriteJSONL(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(t.Header); err != nil {
		return err
	}
	for _, e := range t.Events {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return nil
}

// ReadJSONL reads a trace file (unknown event types are kept; a truncated last line is ignored).
func ReadJSONL(r io.Reader) (*Trace, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return nil, fmt.Errorf("trace: empty file")
	}
	t := &Trace{}
	if err := json.Unmarshal([]byte(lines[0]), &t.Header); err != nil || t.Header.Schema != Schema {
		return nil, fmt.Errorf("trace: first line is not an %s header", Schema)
	}
	for i, l := range lines[1:] {
		var e Event
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			if i == len(lines)-2 {
				break // a truncated final line
			}
			return nil, fmt.Errorf("trace: line %d: %v", i+2, err)
		}
		t.Events = append(t.Events, e)
	}
	return t, nil
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ToolKind classifies a tool by its name (host-neutral).
func ToolKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasPrefix(n, "mcp__") || strings.Contains(n, "mcp"):
		return "mcp"
	case n == "skill" || strings.Contains(n, "skill"):
		return "skill"
	case n == "agent" || n == "task" || strings.Contains(n, "subagent") || strings.Contains(n, "multi_agent"):
		return "subagent"
	case strings.Contains(n, "bash") || strings.Contains(n, "shell") || strings.Contains(n, "exec") || strings.Contains(n, "command") || strings.Contains(n, "terminal"):
		return "shell"
	case strings.Contains(n, "edit") || strings.Contains(n, "replace") || n == "sed_file":
		return "edit"
	case strings.Contains(n, "write") || n == "create":
		return "write"
	case n == "read" || n == "view" || strings.Contains(n, "read_file") || strings.Contains(n, "view_file") || strings.Contains(n, "view_image"):
		return "read"
	case strings.Contains(n, "grep") || strings.Contains(n, "glob") || strings.Contains(n, "list_dir") || strings.Contains(n, "find"):
		return "search"
	case strings.Contains(n, "web") || strings.Contains(n, "fetch") || strings.Contains(n, "url"):
		return "web"
	}
	return "other"
}
