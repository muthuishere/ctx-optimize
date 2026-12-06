package trace

import (
	"image"
	_ "image/gif"  // decoders for fixture dimensions
	_ "image/jpeg" //
	_ "image/png"  //
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Fixture registers a synthetic input file (e.g. the image a scenario asks the host to read):
// an image.fixture event with its size, hash and, for an image, its media type and dimensions.
// Reconcile compares it with what reached the model.
func (b *Builder) Fixture(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	p := Payload{Bytes: len(raw), SHA256: hash(string(raw))}
	typ := "fixture"
	if cfg, format, err := image.DecodeConfig(strings.NewReader(string(raw))); err == nil {
		p.Width, p.Height, p.MediaType, typ = cfg.Width, cfg.Height, "image/"+format, "image.fixture"
	}
	b.fixtures = append(b.fixtures, p)
	b.Add(Event{Type: typ, Actor: "harness", Source: SrcHarness, Output: &p,
		Attrs: map[string]any{"e2e.fixture": filepath.Base(path), "e2e.synthetic": true}}, b.start)
}

// reconcile adds the INFERRED events: each is derived from observed ones, says what from, and is
// never reported as observed. It also ties a subagent a hook names only by its own id to the call
// that spawned it (attribute e2e.parent_inferred_from says so).
//
//   - tool.output.transformed: a hook saw the tool's raw output (PostToolUse) and the model received
//     a different byte count for the same call id (compression, truncation, a host wrapper).
//   - image.compare: a registered image fixture against each image the model received.
//   - subagent.start (inferred): a model conversation the proxy saw with a thread marker that no
//     source reported as a subagent; tied to the subagent tool call whose arguments carry the marker.
//   - tool.correlated: the call ids seen by more than one source (proxy, native, hook).
func (b *Builder) reconcile() {
	// a subagent a hook names only by its own id: the call whose raw result names that id spawned it
	rawIDs := make([]string, 0, len(b.rawOut))
	for id := range b.rawOut {
		rawIDs = append(rawIDs, id)
	}
	sort.Strings(rawIDs)
	for i := range b.evs {
		a := b.evs[i].Agent
		if a == nil || a.Role != "subagent" || a.Parent != "" || len(a.ID) < 6 {
			continue
		}
		for _, id := range rawIDs {
			if strings.Contains(b.rawOut[id], a.ID) {
				cp := *a
				cp.Parent = id
				b.evs[i].Agent = &cp
				if b.evs[i].Attrs == nil {
					b.evs[i].Attrs = map[string]any{}
				}
				b.evs[i].Attrs["e2e.parent_inferred_from"] = "the result of the spawning call names this agent id"
				break
			}
		}
	}
	byID := map[string][]Event{}
	for _, e := range b.evs {
		if e.ToolCallID != "" {
			byID[e.ToolCallID] = append(byID[e.ToolCallID], e)
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		evs := byID[id]
		var raw, got *Event
		srcs := map[string]bool{}
		for i := range evs {
			e := &evs[i]
			srcs[e.Source] = true
			if e.Type == "hook.post_tool" && e.Output != nil && raw == nil {
				raw = e
			}
			if e.Type == "tool.result.delivered" && e.Output != nil && got == nil {
				got = e
			}
		}
		if raw != nil && got != nil && raw.Output.Bytes != got.Output.Bytes {
			saved := raw.Output.Bytes - got.Output.Bytes
			b.Add(Event{Type: "tool.output.transformed", Actor: "host", Source: got.Source, Provenance: Inferred, ToolCallID: id, Tool: raw.Tool, ToolKind: raw.ToolKind, Agent: got.Agent,
				Input: raw.Output, Output: got.Output,
				Attrs: map[string]any{"e2e.inferred_from": "hook.post_tool output vs tool.result.delivered (same call id)", "e2e.bytes_before": raw.Output.Bytes, "e2e.bytes_after": got.Output.Bytes,
					"e2e.bytes_saved": saved, "e2e.tokens_saved_estimated": saved / 4, "e2e.estimate": "bytes/4"}}, b.when(got.at))
		}
		if len(srcs) > 1 {
			last := evs[0].at
			for _, e := range evs {
				if e.at > last {
					last = e.at
				}
			}
			var ss []string
			for s := range srcs {
				ss = append(ss, s)
			}
			sort.Strings(ss)
			b.Add(Event{Type: "tool.correlated", Actor: "harness", Source: SrcHarness, Provenance: Inferred, ToolCallID: id,
				Attrs: map[string]any{"e2e.sources": strings.Join(ss, ","), "e2e.inferred_from": "the same tool-call id in several sources"}}, b.when(last))
		}
	}
	// images
	for _, e := range append([]Event(nil), b.evs...) {
		if e.Type != "image.delivered" || e.Output == nil {
			continue
		}
		for _, f := range b.fixtures {
			if f.Width == 0 {
				continue
			}
			same := f.SHA256 == e.Output.SHA256
			b.Add(Event{Type: "image.compare", Actor: "harness", Source: SrcHarness, Provenance: Inferred, ToolCallID: e.ToolCallID, Agent: e.Agent,
				Input: &Payload{Bytes: f.Bytes, SHA256: f.SHA256, MediaType: f.MediaType, Width: f.Width, Height: f.Height}, Output: e.Output,
				Attrs: map[string]any{"e2e.transformed": !same, "e2e.bytes_before": f.Bytes, "e2e.bytes_after": e.Output.Bytes,
					"e2e.image_tokens_before_estimated": tokensForImage(f.Width, f.Height), "e2e.image_tokens_after_estimated": tokensForImage(e.Output.Width, e.Output.Height),
					"e2e.estimate": "anthropic width*height/750", "e2e.inferred_from": "image.fixture vs image.delivered"}}, b.when(e.at))
		}
	}
	// subagent conversations the proxy saw
	observedSub := false
	for _, e := range b.evs {
		if e.Provenance == Observed && e.Source != SrcProxy && (strings.HasPrefix(e.Type, "subagent.") || (e.Agent != nil && e.Agent.Role == "subagent")) {
			observedSub = true
		}
	}
	firstThread := map[string]Event{}
	var threads []string
	for _, e := range b.evs {
		if e.Type == "model.request" && e.Agent != nil && e.Agent.Role == "subagent" && e.Agent.Name != "" {
			if _, ok := firstThread[e.Agent.Name]; !ok {
				firstThread[e.Agent.Name] = e
				threads = append(threads, e.Agent.Name)
			}
		}
	}
	for _, th := range threads {
		e := firstThread[th]
		parent := ""
		for id, in := range b.callInput {
			if strings.Contains(in, th) && (parent == "" || id < parent) {
				parent = id
			}
		}
		attrs := map[string]any{"e2e.inferred_from": "a model conversation whose first user message carries the scripted marker " + th, "e2e.thread": th}
		if observedSub {
			attrs["e2e.note"] = "the host also reported subagent events (see source native/hook)"
		}
		e.Agent.Parent = parent
		for i := range b.evs { // every proxy event of that conversation hangs under the spawning call
			if b.evs[i].Source == SrcProxy && b.evs[i].Agent != nil && b.evs[i].Agent.Name == th {
				b.evs[i].Agent.Parent = parent
			}
		}
		b.Add(Event{Type: "subagent.start", Actor: "host", Source: SrcProxy, Provenance: Inferred, Agent: &Agent{Role: "subagent", Name: th, ID: th, Parent: parent}, Attrs: attrs}, b.when(e.at-1))
	}
}

// when turns an internal time back into a time for Add (unknown stays unknown).
func (b *Builder) when(us int64) time.Time {
	if us <= 0 {
		return time.Time{}
	}
	return time.UnixMicro(us)
}
