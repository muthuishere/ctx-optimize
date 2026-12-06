package trace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
)

const previewCap = 240

func i64(v int64) *int64 { return &v }

// tokensForImage is Anthropic's documented estimate for an image: width*height/750 tokens.
func tokensForImage(w, h int) int { return w * h / 750 }

// FromProxy adds what the model wire showed: every model request and response (usage, faults,
// side calls, which scripted conversation answered), every tool call the model asked for, every
// tool result the host sent back (size, hash, preview, images), and non-model HTTP traffic.
func (b *Builder) FromProxy(recs []proxy.Record) {
	seen := map[string]int{}         // conversation -> tool results already reported
	pending := map[string][]string{} // conversation -> call ids asked for, not yet delivered
	for _, r := range recs {
		at := time.UnixMilli(r.StartMs)
		if r.StartMs == 0 {
			at = time.Time{}
		}
		if !r.Model {
			b.Add(Event{Type: "net.http", Actor: "host", Source: SrcProxy, Status: statusOf(r.Status),
				Attrs: map[string]any{"http.request.method": r.Method, "url.path": r.Path, "http.response.status_code": r.Status, "e2e.reply": r.Reply}}, at)
			continue
		}
		ag := &Agent{Role: "main", Name: "main"}
		if r.Thread != "" {
			ag = &Agent{Role: "subagent", Name: r.Thread, ID: r.Thread}
		}
		attrs := map[string]any{"gen_ai.operation.name": "chat", "gen_ai.request.model": r.ModelName, "gen_ai.provider.name": r.Wire,
			"e2e.request_n": r.N, "e2e.loop": r.Loop, "e2e.side_call": r.Side, "e2e.tools_offered": r.NTools, "e2e.messages": r.NMessages, "e2e.stream": r.Stream}
		if r.Fault != "" {
			attrs["e2e.fault"] = r.Fault
		}
		if len(r.ProbeHits) > 0 {
			attrs["e2e.probe_hits"] = r.ProbeHits
		}
		b.Add(Event{Type: "model.request", Actor: "host", Source: SrcProxy, Agent: ag, Model: r.ModelName, Provider: r.Wire, Attrs: attrs}, at)
		// the tool results this request delivers for the first time
		conv := r.Thread + "|" + r.FirstUserSHA
		for i := seen[conv]; i < len(r.ToolResultBytes); i++ {
			id, byOrder := "", false
			if i < len(r.ToolResultIDs) {
				id = r.ToolResultIDs[i]
			}
			if id == "" && len(pending[conv]) > 0 { // the wire carries no call id (Gemini): by order
				id, byOrder = pending[conv][0], true
			}
			if q := pending[conv]; len(q) > 0 {
				for k, p := range q {
					if p == id {
						pending[conv] = append(q[:k:k], q[k+1:]...)
						break
					}
				}
			}
			text := ""
			if i < len(r.ToolResults) {
				text = r.ToolResults[i]
			}
			p, red := b.Payload(text, previewCap)
			p.Bytes = r.ToolResultBytes[i] // exact bytes the model received (the logged text is normalised)
			ev := Event{Type: "tool.result.delivered", Actor: "host", Source: SrcProxy, Agent: ag, ToolCallID: id, Output: p, Redacted: red,
				Attrs: map[string]any{"e2e.request_n": r.N, "e2e.sha256_of": "normalised text"}}
			if byOrder {
				ev.Attrs["e2e.call_id_by_order"] = "the wire carries no call id; matched to the oldest undelivered call of this conversation"
			}
			b.Add(ev, at)
			for _, im := range r.Images {
				if im.ToolResult != i {
					continue
				}
				b.Add(Event{Type: "image.delivered", Actor: "host", Source: SrcProxy, Agent: ag, ToolCallID: id,
					Output: &Payload{Bytes: im.Bytes, SHA256: im.SHA256, MediaType: im.MediaType, Width: im.Width, Height: im.Height},
					Attrs:  map[string]any{"e2e.image_tokens_estimated": tokensForImage(im.Width, im.Height), "e2e.estimate": "anthropic width*height/750"}}, at)
			}
		}
		if len(r.ToolResultBytes) > seen[conv] {
			seen[conv] = len(r.ToolResultBytes)
		}
		resp := map[string]any{"e2e.request_n": r.N, "http.response.status_code": r.Status, "e2e.reply": r.Reply, "e2e.response_bytes": r.ResponseBytes}
		if r.Usage != nil {
			resp["gen_ai.usage.input_tokens"], resp["gen_ai.usage.output_tokens"] = r.Usage.In, r.Usage.Out
			resp["e2e.usage_measurement"] = "scripted by the mock model (exact)"
		}
		if r.ClientGaveUpMs > 0 {
			resp["e2e.client_gave_up_after_ms"] = r.ClientGaveUpMs
		}
		st := statusOf(r.Status)
		if r.Fault != "" {
			resp["e2e.fault"] = r.Fault
			if st == "ok" {
				st = "fault"
			}
		}
		b.Add(Event{Type: "model.response", Actor: "model", Source: SrcProxy, Agent: ag, Model: r.ModelName, Provider: r.Wire, Status: st,
			DurationMs: i64(r.DurationMs), Attrs: resp}, at.Add(time.Duration(r.DurationMs)*time.Millisecond))
		for i, c := range r.Calls {
			if !r.Side {
				pending[conv] = append(pending[conv], c.ID)
			}
			e := Event{Type: "tool.call.requested", Actor: "model", Source: SrcProxy, Agent: ag, ToolCallID: c.ID, Tool: c.Name, ToolKind: ToolKind(c.Name),
				Attrs: map[string]any{"e2e.request_n": r.N, "gen_ai.tool.call.id": c.ID, "gen_ai.tool.name": c.Name, "e2e.side_call": r.Side,
					"e2e.parallel_index": i, "e2e.parallel_width": len(r.Calls)}}
			if c.Input != "" {
				e.Input, e.Redacted = b.Payload(c.Input, previewCap)
				b.callInput[c.ID] = c.Input
			}
			b.Add(e, at.Add(time.Duration(r.DurationMs)*time.Millisecond))
		}
	}
}

func statusOf(code int) string {
	switch {
	case code == 0:
		return ""
	case code < 400:
		return "ok"
	}
	return "error"
}

// FromHarness adds the process lifecycle and the egress guard.
// Egress is one blocked attempt for the trace: "kind target", and whether the adapter declares it
// (a known attempt: still denied, listed with its reason).
type Egress struct {
	Address string
	Known   bool
	Reason  string
}

func (b *Builder) FromHarness(start time.Time, dur time.Duration, exit int, timedOut bool, denied []Egress, guardChanged []string) {
	b.Add(Event{Type: "agent.process.start", Actor: "harness", Source: SrcHarness}, start)
	for _, d := range denied {
		attrs := map[string]any{"server.address": d.Address, "e2e.egress.known": d.Known}
		if d.Known {
			attrs["e2e.egress.reason"] = d.Reason
		}
		b.Add(Event{Type: "net.egress.denied", Actor: "host", Source: SrcHarness, Status: "denied", Decision: "deny", Attrs: attrs}, time.Time{})
	}
	st := "ok"
	if timedOut {
		st = "timeout"
	} else if exit != 0 {
		st = "error"
	}
	attrs := map[string]any{"process.exit.code": exit, "e2e.timed_out": timedOut}
	if len(guardChanged) > 0 {
		attrs["e2e.tripwire_changed"] = guardChanged
	}
	b.Add(Event{Type: "agent.process.end", Actor: "harness", Source: SrcHarness, Status: st, DurationMs: i64(dur.Milliseconds()), Attrs: attrs}, start.Add(dur))
}

// HookEvent maps a host hook event name to a trace type.
var hookTypes = map[string]string{
	"sessionstart": "hook.session_start", "userpromptsubmit": "hook.user_prompt", "userpromptsubmitted": "hook.user_prompt",
	"pretooluse": "hook.pre_tool", "posttooluse": "hook.post_tool", "posttoolusefailure": "hook.post_tool_failure",
	"subagentstart": "subagent.start", "subagentstop": "subagent.end", "stop": "hook.stop", "sessionend": "hook.session_end",
	"erroroccurred": "hook.error", "notification": "hook.notification", "precompact": "hook.pre_compact", "permissiondenied": "hook.permission_denied",
}

// FromHooks reads the payloads the recording hook stored (one file per invocation, named
// "<Event>.<random>", ordered by modification time). Claude-format payloads (Claude, Codex, Grok)
// and Copilot payloads are both understood.
func (b *Builder) FromHooks(dir string) int {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	type f struct {
		name string
		at   time.Time
	}
	var fs []f
	for _, e := range ents {
		if info, err := e.Info(); err == nil && !e.IsDir() {
			fs = append(fs, f{e.Name(), info.ModTime()})
		}
	}
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].at.Before(fs[j].at) })
	n := 0
	for _, x := range fs {
		raw, err := os.ReadFile(filepath.Join(dir, x.name))
		if err != nil {
			continue
		}
		event, _, _ := strings.Cut(x.name, ".")
		var p map[string]any
		if json.Unmarshal(raw, &p) != nil {
			continue
		}
		if s, _ := p["hook_event_name"].(string); s != "" {
			event = s
		}
		typ := hookTypes[strings.ToLower(event)]
		if typ == "" {
			typ = "hook." + strings.ToLower(event)
		}
		e := Event{Type: typ, Actor: "hook", Source: SrcHook, Attrs: map[string]any{"e2e.hook_event": event}}
		e.SessionID = str(p, "session_id", "sessionId")
		e.Tool = str(p, "tool_name", "toolName")
		e.ToolCallID = str(p, "tool_use_id", "toolUseId", "tool_call_id")
		if e.Tool != "" {
			e.ToolKind = ToolKind(e.Tool)
		}
		if aid := str(p, "agent_id", "agentId"); aid != "" || strings.HasPrefix(typ, "subagent.") {
			e.Agent = &Agent{Role: "subagent", ID: aid, Name: str(p, "agent_type", "agentType", "subagent_type")}
		}
		if in, ok := firstOf(p, "tool_input", "toolArgs"); ok {
			e.Input, e.Redacted = b.Payload(asText(in), previewCap)
		}
		if out, ok := firstOf(p, "tool_response", "toolResult"); ok {
			b.keepRaw(e.ToolCallID, asText(out))
			var red []string
			e.Output, red = b.Payload(asText(out), previewCap)
			e.Redacted = append(e.Redacted, red...)
		}
		if pr := str(p, "prompt"); pr != "" {
			e.Input, e.Redacted = b.Payload(pr, previewCap)
		}
		if er := str(p, "error"); er != "" {
			e.Status, e.Attrs["error.type"] = "error", er
		}
		if typ == "hook.post_tool_failure" {
			e.Status = "error"
		}
		b.Add(e, x.at)
		n++
	}
	return n
}

func str(p map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := p[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func firstOf(p map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := p[k]; ok && v != nil {
			return v, true
		}
	}
	return nil, false
}

// asText renders a hook/native payload as the text a size and hash are taken of: a string as is,
// a tool response's stdout/content when it has one, else its JSON.
func asText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		for _, k := range []string{"stdout", "content", "output", "textResultForLlm", "result"} {
			if s, ok := t[k].(string); ok {
				return s
			}
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}
