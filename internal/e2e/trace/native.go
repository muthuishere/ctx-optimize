package trace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// Native adds the events a host printed in its own machine-readable output. Supported: claude
// (stream-json), codex (exec --json), copilot (--output-format json), opencode (run --format json),
// grok (stream-json), agy (stream-json). It returns the number of events added (0 = no parser or
// nothing recognised). Thinking/reasoning blocks are never read.
func (b *Builder) Native(hostName string, stdout []byte) int {
	parse := map[string]func(map[string]any) []timed{
		"claude": claudeNative, "codex": codexNative, "copilot": copilotNative,
		"opencode": opencodeNative, "grok": grokNative, "agy": agyNative,
	}[hostName]
	if parse == nil {
		return 0
	}
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		for _, t := range parse(m) {
			t.e.Source = SrcNative
			if t.e.Actor == "" {
				t.e.Actor = "host"
			}
			if t.in != "" {
				t.e.Input, t.e.Redacted = b.Payload(t.in, previewCap)
			}
			if t.hasOut {
				b.keepRaw(t.e.ToolCallID, t.out)
				var red []string
				t.e.Output, red = b.Payload(t.out, previewCap)
				t.e.Redacted = append(t.e.Redacted, red...)
			}
			b.Add(t.e, t.at)
			n++
		}
	}
	return n
}

// timed is one parsed event with its raw input/output text (turned into bounded payloads by Native).
type timed struct {
	e      Event
	at     time.Time
	in     string
	out    string
	hasOut bool
}

func s(m map[string]any, k string) string { v, _ := m[k].(string); return v }

func mm(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }

func num(v any) (int64, bool) {
	switch t := v.(type) {
	case int:
		return int64(t), true
	case int64:
		return t, true
	case float64:
		return int64(t), true
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	}
	return 0, false
}

func isoTime(v string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, v)
	return t
}

func msTime(v any) time.Time {
	if n, ok := num(v); ok && n > 0 {
		return time.UnixMilli(n)
	}
	return time.Time{}
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func usageAttrs(in, out any, measurement string) map[string]any {
	a := map[string]any{"e2e.usage_measurement": measurement}
	if n, ok := num(in); ok {
		a["gen_ai.usage.input_tokens"] = n
	}
	if n, ok := num(out); ok {
		a["gen_ai.usage.output_tokens"] = n
	}
	return a
}

// --- Claude Code stream-json ---------------------------------------------------------------

func claudeNative(m map[string]any) []timed {
	at := isoTime(s(m, "timestamp"))
	ag := &Agent{Role: "main", Name: "main"}
	if p := s(m, "parent_tool_use_id"); p != "" {
		ag = &Agent{Role: "subagent", Parent: p}
	}
	switch s(m, "type") {
	case "system":
		if s(m, "subtype") == "init" {
			tools, _ := m["tools"].([]any)
			return []timed{{e: Event{Type: "agent.start", SessionID: s(m, "session_id"), Model: s(m, "model"), Agent: ag,
				Attrs: map[string]any{"e2e.tools_available": len(tools), "e2e.host_version": s(m, "claude_code_version"), "e2e.permission_mode": s(m, "permissionMode")}}, at: at}}
		}
	case "assistant":
		msg := mm(m, "message")
		ag.ActualModel = s(msg, "model")
		var out []timed
		content, _ := msg["content"].([]any)
		for _, c := range content {
			co, _ := c.(map[string]any)
			switch s(co, "type") {
			case "tool_use":
				in := mm(co, "input")
				e := Event{Type: "tool.call", Actor: "agent", Agent: ag, Model: s(msg, "model"), ToolCallID: s(co, "id"), Tool: s(co, "name"), ToolKind: ToolKind(s(co, "name")),
					Attrs: map[string]any{"gen_ai.tool.call.id": s(co, "id"), "gen_ai.tool.name": s(co, "name")}}
				if e.ToolKind == "subagent" {
					e.Attrs["e2e.requested_subagent_type"], e.Attrs["e2e.requested_model"] = in["subagent_type"], in["model"]
				}
				out = append(out, timed{e: e, at: at, in: js(in)})
			case "text":
				out = append(out, timed{e: Event{Type: "assistant.message", Actor: "agent", Agent: ag, Model: s(msg, "model")}, at: at, out: s(co, "text"), hasOut: true})
			}
		}
		if u := mm(msg, "usage"); u != nil {
			out = append(out, timed{e: Event{Type: "usage", Agent: ag, Model: s(msg, "model"), Attrs: usageAttrs(u["input_tokens"], u["output_tokens"], "reported by the host per message")}, at: at})
		}
		return out
	case "user":
		msg := mm(m, "message")
		meta := map[string]string{}
		if tm, ok := m["tool_result_meta"].([]any); ok {
			for _, x := range tm {
				xo, _ := x.(map[string]any)
				if pd := mm(xo, "permission_decision"); pd != nil {
					meta[s(xo, "id")] = fmt.Sprint(firstNonEmpty(pd["behavior"], pd["decision"], pd["type"]))
				}
			}
		}
		var out []timed
		content, _ := msg["content"].([]any)
		for _, c := range content {
			co, _ := c.(map[string]any)
			if s(co, "type") != "tool_result" {
				continue
			}
			e := Event{Type: "tool.result", Actor: "tool", Agent: ag, ToolCallID: s(co, "tool_use_id"), Status: "ok", Decision: meta[s(co, "tool_use_id")]}
			if isErr, _ := co["is_error"].(bool); isErr {
				e.Status = "error"
			}
			out = append(out, timed{e: e, at: at, out: textContent(co["content"]), hasOut: true})
		}
		return out
	case "result":
		e := Event{Type: "agent.end", Agent: ag, SessionID: s(m, "session_id"), Status: "ok", Attrs: map[string]any{"e2e.subtype": s(m, "subtype")}}
		if isErr, _ := m["is_error"].(bool); isErr {
			e.Status = "error"
		}
		if d, ok := num(m["duration_ms"]); ok {
			e.DurationMs = &d
		}
		if c, ok := m["total_cost_usd"].(float64); ok {
			e.Attrs["e2e.cost_usd"], e.Attrs["e2e.cost_measurement"] = c, "estimated by the host from its price table"
		}
		if u := mm(m, "usage"); u != nil {
			for k, v := range usageAttrs(u["input_tokens"], u["output_tokens"], "reported by the host (session total)") {
				e.Attrs[k] = v
			}
			e.Attrs["gen_ai.usage.cache_read_input_tokens"] = u["cache_read_input_tokens"]
		}
		return []timed{{e: e}}
	}
	return nil
}

func firstNonEmpty(vs ...any) any {
	for _, v := range vs {
		if v != nil && v != "" {
			return v
		}
	}
	return ""
}

func textContent(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var sb bytes.Buffer
		for _, x := range t {
			if xo, ok := x.(map[string]any); ok {
				if tx, ok := xo["text"].(string); ok {
					sb.WriteString(tx)
				} else if xo["type"] == "image" {
					sb.WriteString("[image]")
				}
			}
		}
		return sb.String()
	}
	return js(v)
}

// --- Codex exec --json -------------------------------------------------------------------

func codexNative(m map[string]any) []timed {
	switch s(m, "type") {
	case "thread.started":
		return []timed{{e: Event{Type: "agent.start", SessionID: s(m, "thread_id"), Agent: &Agent{Role: "main", Name: "main"}}}}
	case "turn.completed":
		u := mm(m, "usage")
		return []timed{{e: Event{Type: "usage", Attrs: usageAttrs(u["input_tokens"], u["output_tokens"], "reported by the host per turn")}}}
	case "item.started", "item.completed":
		it := mm(m, "item")
		kind := s(it, "type")
		started := s(m, "type") == "item.started"
		switch kind {
		case "command_execution", "mcp_tool_call", "file_change", "web_search":
			tool := map[string]string{"command_execution": "exec_command", "mcp_tool_call": "mcp", "file_change": "apply_patch", "web_search": "web_search"}[kind]
			if started {
				return []timed{{e: Event{Type: "tool.call", Actor: "agent", Tool: tool, ToolKind: ToolKind(tool), Attrs: map[string]any{"e2e.item_id": s(it, "id")}}, in: firstStr(it, "command", "query")}}
			}
			e := Event{Type: "tool.result", Actor: "tool", Tool: tool, ToolKind: ToolKind(tool), Status: "ok", Attrs: map[string]any{"e2e.item_id": s(it, "id")}}
			if c, ok := num(it["exit_code"]); ok {
				e.Attrs["process.exit.code"] = c
				if c != 0 {
					e.Status = "error"
				}
			}
			if st := s(it, "status"); st == "failed" || st == "declined" {
				e.Status = st
			}
			return []timed{{e: e, out: s(it, "aggregated_output"), hasOut: true}}
		case "agent_message":
			if !started {
				return []timed{{e: Event{Type: "assistant.message", Actor: "agent"}, out: s(it, "text"), hasOut: true}}
			}
		case "error":
			return []timed{{e: Event{Type: "host.error", Status: "error"}, out: s(it, "message"), hasOut: true}}
		}
	}
	return nil
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := s(m, k); v != "" {
			return v
		}
	}
	return ""
}

// --- Copilot CLI --output-format json ---------------------------------------------------------

func copilotNative(m map[string]any) []timed {
	at := isoTime(s(m, "timestamp"))
	d := mm(m, "data")
	switch s(m, "type") {
	case "session.start":
		return []timed{{e: Event{Type: "agent.start", SessionID: s(d, "sessionId"), Model: s(d, "selectedModel"), Agent: &Agent{Role: "main", Name: "main"},
			Attrs: map[string]any{"e2e.host_version": s(d, "copilotVersion")}}, at: at}}
	case "user.message":
		return []timed{{e: Event{Type: "prompt.user", Actor: "user"}, at: at, in: s(d, "content")}}
	case "tool.execution_start":
		return []timed{{e: Event{Type: "tool.call", Actor: "agent", ToolCallID: s(d, "toolCallId"), Tool: s(d, "toolName"), ToolKind: ToolKind(s(d, "toolName")), Model: s(d, "model")}, at: at, in: js(d["arguments"])}}
	case "tool.execution_complete":
		e := Event{Type: "tool.result", Actor: "tool", ToolCallID: s(d, "toolCallId"), Status: "ok", Model: s(d, "model")}
		if ok, _ := d["success"].(bool); !ok {
			e.Status = "error"
		}
		if se := mm(d, "shellExecution"); se != nil {
			e.Attrs = map[string]any{"process.exit.code": se["exitCode"]}
		}
		return []timed{{e: e, at: at, out: s(mm(d, "result"), "content"), hasOut: true}}
	case "assistant.message":
		return []timed{{e: Event{Type: "assistant.message", Actor: "agent", Model: s(d, "model")}, at: at, out: s(d, "content"), hasOut: true}}
	case "subagent.started", "subagent.completed", "subagent.failed":
		typ := map[string]string{"subagent.started": "subagent.start", "subagent.completed": "subagent.end", "subagent.failed": "subagent.end"}[s(m, "type")]
		e := Event{Type: typ, Actor: "agent", Agent: &Agent{Role: "subagent", Parent: s(d, "toolCallId"), Name: firstStr(d, "agentName", "agentDisplayName")}}
		if s(m, "type") == "subagent.failed" {
			e.Status = "error"
		}
		return []timed{{e: e, at: at}}
	case "result":
		e := Event{Type: "agent.end", Status: "ok", Attrs: map[string]any{"process.exit.code": m["exitCode"]}}
		if c, ok := num(m["exitCode"]); ok && c != 0 {
			e.Status = "error"
		}
		return []timed{{e: e, at: at}}
	}
	return nil
}

// --- OpenCode run --format json -------------------------------------------------------------

func opencodeNative(m map[string]any) []timed {
	at := msTime(m["timestamp"])
	p := mm(m, "part")
	switch s(m, "type") {
	case "tool_use":
		st := mm(p, "state")
		id := firstStr(p, "callID", "id")
		call := timed{e: Event{Type: "tool.call", Actor: "agent", ToolCallID: id, Tool: s(p, "tool"), ToolKind: ToolKind(s(p, "tool")), SessionID: s(m, "sessionID")}, at: msTime(mm(st, "time")["start"]), in: js(st["input"])}
		if call.at.IsZero() {
			call.at = at
		}
		res := Event{Type: "tool.result", Actor: "tool", ToolCallID: id, Tool: s(p, "tool"), Status: "ok"}
		if v := s(st, "status"); v == "error" {
			res.Status = "error"
		}
		end := msTime(mm(st, "time")["end"])
		if end.IsZero() {
			end = at
		}
		return []timed{call, {e: res, at: end, out: s(st, "output"), hasOut: true}}
	case "text":
		return []timed{{e: Event{Type: "assistant.message", Actor: "agent"}, at: at, out: s(p, "text"), hasOut: true}}
	case "step_finish":
		tk := mm(p, "tokens")
		a := usageAttrs(tk["input"], tk["output"], "reported by the host per step")
		if c, ok := p["cost"].(float64); ok {
			a["e2e.cost_usd"], a["e2e.cost_measurement"] = c, "reported by the host"
		}
		return []timed{{e: Event{Type: "usage", Attrs: a}, at: at}}
	}
	return nil
}

// --- Grok stream-json -----------------------------------------------------------------------

func grokNative(m map[string]any) []timed {
	at := msTime(m["timestamp_ms"])
	switch s(m, "type") {
	case "system":
		return []timed{{e: Event{Type: "agent.start", SessionID: s(m, "session_id"), Model: s(m, "model"), Agent: &Agent{Role: "main", Name: "main"}}, at: at}}
	case "user":
		return []timed{{e: Event{Type: "prompt.user", Actor: "user"}, at: at, in: textContent(mm(m, "message")["content"])}}
	case "tool_call":
		tc := mm(m, "tool_call")
		tool, body := "", map[string]any{}
		for k, v := range tc {
			if vo, ok := v.(map[string]any); ok {
				tool, body = k, vo // e.g. shellToolCall
			}
		}
		if s(m, "subtype") == "started" {
			return []timed{{e: Event{Type: "tool.call", Actor: "agent", ToolCallID: s(m, "call_id"), Tool: tool, ToolKind: ToolKind(tool)}, at: msTime(tc["startedAtMs"]), in: js(body["args"])}}
		}
		e := Event{Type: "tool.result", Actor: "tool", ToolCallID: s(m, "call_id"), Tool: tool, Status: "ok"}
		if st, ok := num(tc["startedAtMs"]); ok {
			if en, ok2 := num(tc["completedAtMs"]); ok2 {
				d := en - st
				e.DurationMs = &d
			}
		}
		return []timed{{e: e, at: msTime(tc["completedAtMs"]), out: asText(body["result"]), hasOut: true}}
	case "assistant":
		return []timed{{e: Event{Type: "assistant.message", Actor: "agent"}, at: at, out: textContent(mm(m, "message")["content"]), hasOut: true}}
	case "result":
		u := mm(m, "usage")
		e := Event{Type: "agent.end", Status: "ok", Attrs: usageAttrs(u["inputTokens"], u["outputTokens"], "reported by the host (session total)")}
		if isErr, _ := m["is_error"].(bool); isErr {
			e.Status = "error"
		}
		if d, ok := num(m["duration_ms"]); ok {
			e.DurationMs = &d
		}
		return []timed{{e: e, at: at}}
	}
	return nil
}

// --- Antigravity stream-json ----------------------------------------------------------------

func agyNative(m map[string]any) []timed {
	switch s(m, "event") {
	case "init":
		in := mm(m, "init")
		tools, _ := in["tools"].([]any)
		return []timed{{e: Event{Type: "agent.start", SessionID: s(m, "conversation_id"), Agent: &Agent{Role: "main", Name: "main"}, Attrs: map[string]any{"e2e.tools_available": len(tools)}}}}
	case "step_update":
		su := mm(m, "step_update")
		if s(su, "state") != "DONE" {
			return nil
		}
		switch s(su, "step_type") {
		case "tool":
			ti := mm(su, "tool_info")
			name := firstStr(su, "tool_name")
			return []timed{{e: Event{Type: "tool.call", Actor: "agent", Tool: name, ToolKind: ToolKind(name), Status: "ok", Attrs: map[string]any{"e2e.step_index": su["step_index"]}}, in: js(ti["parameters"])}}
		case "agent_response":
			u := mm(su, "usage")
			return []timed{{e: Event{Type: "usage", Attrs: usageAttrs(u["input_tokens"], u["output_tokens"], "reported by the host per step")}}}
		case "user_input":
			return []timed{{e: Event{Type: "prompt.user", Actor: "user"}}}
		}
	case "result":
		r := mm(m, "result")
		u := mm(r, "usage")
		e := Event{Type: "agent.end", Status: "ok", Attrs: usageAttrs(u["input_tokens"], u["output_tokens"], "reported by the host (session total)")}
		if s(r, "status") != "SUCCESS" {
			e.Status = "error"
		}
		return []timed{{e: e, out: s(r, "response"), hasOut: true}}
	}
	return nil
}
