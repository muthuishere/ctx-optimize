package wire

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Call is one tool call the scripted model makes.
type Call struct {
	ID    string
	Name  string
	Input map[string]any
}

// Turn is one scripted model answer: tool calls, or text.
type Turn struct {
	Calls []Call
	Text  string
}

// Usage is the token usage the scripted model reports.
type Usage struct{ In, Out int }

// Events renders a turn as the ordered SSE events of the wire (each element is one complete
// event including its trailing blank line), so a recorder can store them one per chunk.
func Events(k Kind, id, model string, t Turn, u Usage) []string {
	switch k {
	case Responses:
		return responsesEvents(id, t, u)
	case Chat:
		return chatEvents(id, model, t, u)
	case Gemini:
		return []string{sse("", geminiResponse(id, model, t, u))}
	default:
		return anthropicEvents(id, model, t, u)
	}
}

func sse(name string, v any) string {
	b, _ := json.Marshal(v)
	if name == "" {
		return "data: " + string(b) + "\n\n"
	}
	return "event: " + name + "\ndata: " + string(b) + "\n\n"
}

func anthropicEvents(id, model string, t Turn, u Usage) []string {
	var ev []string
	ev = append(ev, sse("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": id, "type": "message", "role": "assistant", "model": model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": u.In, "output_tokens": 1, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}}}))
	stop := "end_turn"
	idx := 0
	if t.Text != "" {
		ev = append(ev,
			sse("content_block_start", map[string]any{"type": "content_block_start", "index": idx, "content_block": map[string]any{"type": "text", "text": ""}}),
			sse("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx, "delta": map[string]any{"type": "text_delta", "text": t.Text}}),
			sse("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx}))
		idx++
	}
	for _, c := range t.Calls {
		stop = "tool_use"
		in, _ := json.Marshal(c.Input)
		ev = append(ev,
			sse("content_block_start", map[string]any{"type": "content_block_start", "index": idx, "content_block": map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": map[string]any{}}}),
			sse("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(in)}}),
			sse("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx}))
		idx++
	}
	ev = append(ev,
		sse("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}, "usage": map[string]any{"output_tokens": u.Out}}),
		sse("message_stop", map[string]any{"type": "message_stop"}))
	return ev
}

func responsesEvents(id string, t Turn, u Usage) []string {
	ev := []string{sse("response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": id}})}
	n := 0
	if t.Text != "" {
		n++
		ev = append(ev, sse("response.output_item.done", map[string]any{"type": "response.output_item.done", "item": map[string]any{
			"type": "message", "role": "assistant", "id": fmt.Sprintf("msg_%s_%d", id, n), "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": t.Text, "annotations": []any{}}}}}))
	}
	for _, c := range t.Calls {
		n++
		args, _ := json.Marshal(c.Input)
		ev = append(ev, sse("response.output_item.done", map[string]any{"type": "response.output_item.done", "item": map[string]any{
			"type": "function_call", "id": fmt.Sprintf("fc_%s_%d", id, n), "call_id": c.ID, "name": c.Name, "arguments": string(args), "status": "completed"}}))
	}
	ev = append(ev, sse("response.completed", map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "usage": map[string]any{
		"input_tokens": u.In, "input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens": u.Out,
		"output_tokens_details": map[string]any{"reasoning_tokens": 0}, "total_tokens": u.In + u.Out}}}))
	return ev
}

func chatEvents(id, model string, t Turn, u Usage) []string {
	var ev []string
	delta := map[string]any{"role": "assistant"}
	finish := "stop"
	if t.Text != "" {
		delta["content"] = t.Text
	}
	if len(t.Calls) > 0 {
		finish = "tool_calls"
		var tcs []any
		for i, c := range t.Calls {
			args, _ := json.Marshal(c.Input)
			tcs = append(tcs, map[string]any{"index": i, "id": c.ID, "type": "function", "function": map[string]any{"name": c.Name, "arguments": string(args)}})
		}
		delta["tool_calls"] = tcs
	}
	ev = append(ev,
		sse("", map[string]any{"id": id, "object": "chat.completion.chunk", "model": model, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}}}),
		sse("", map[string]any{"id": id, "object": "chat.completion.chunk", "model": model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}},
			"usage": map[string]any{"prompt_tokens": u.In, "completion_tokens": u.Out, "total_tokens": u.In + u.Out}}),
		"data: [DONE]\n\n")
	return ev
}

// geminiResponse is one GenerateContentResponse: text and functionCall parts, usageMetadata.
func geminiResponse(id, model string, t Turn, u Usage) map[string]any {
	var parts []any
	if t.Text != "" {
		parts = append(parts, map[string]any{"text": t.Text})
	}
	for _, c := range t.Calls {
		parts = append(parts, map[string]any{"functionCall": map[string]any{"id": c.ID, "name": c.Name, "args": c.Input}})
	}
	if len(parts) == 0 {
		parts = []any{map[string]any{"text": ""}}
	}
	return map[string]any{
		"candidates":    []any{map[string]any{"index": 0, "content": map[string]any{"role": "model", "parts": parts}, "finishReason": "STOP"}},
		"usageMetadata": map[string]any{"promptTokenCount": u.In, "candidatesTokenCount": u.Out, "totalTokenCount": u.In + u.Out},
		"modelVersion":  model, "responseId": id,
	}
}

// JSONBody renders a non-streaming answer (Anthropic and Chat; Responses clients always stream).
func JSONBody(k Kind, id, model string, t Turn, u Usage) []byte {
	switch k {
	case Gemini:
		b, _ := json.Marshal(geminiResponse(id, model, t, u))
		return b
	case Chat:
		msg := map[string]any{"role": "assistant", "content": t.Text}
		finish := "stop"
		if len(t.Calls) > 0 {
			finish = "tool_calls"
			var tcs []any
			for _, c := range t.Calls {
				args, _ := json.Marshal(c.Input)
				tcs = append(tcs, map[string]any{"id": c.ID, "type": "function", "function": map[string]any{"name": c.Name, "arguments": string(args)}})
			}
			msg["tool_calls"] = tcs
		}
		b, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion", "model": model,
			"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}},
			"usage":   map[string]any{"prompt_tokens": u.In, "completion_tokens": u.Out, "total_tokens": u.In + u.Out}})
		return b
	case Responses:
		var out []any
		if t.Text != "" {
			out = append(out, map[string]any{"type": "message", "role": "assistant", "id": "msg_" + id, "status": "completed",
				"content": []any{map[string]any{"type": "output_text", "text": t.Text, "annotations": []any{}}}})
		}
		for i, c := range t.Calls {
			args, _ := json.Marshal(c.Input)
			out = append(out, map[string]any{"type": "function_call", "id": fmt.Sprintf("fc_%s_%d", id, i), "call_id": c.ID, "name": c.Name, "arguments": string(args), "status": "completed"})
		}
		b, _ := json.Marshal(map[string]any{"id": id, "object": "response", "model": model, "status": "completed", "output": out,
			"usage": map[string]any{"input_tokens": u.In, "output_tokens": u.Out, "total_tokens": u.In + u.Out}})
		return b
	}
	var blocks []any
	stop := "end_turn"
	if t.Text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": t.Text})
	}
	for _, c := range t.Calls {
		stop = "tool_use"
		blocks = append(blocks, map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": c.Input})
	}
	if len(blocks) == 0 {
		blocks = []any{map[string]any{"type": "text", "text": strings.TrimSpace(t.Text)}}
	}
	b, _ := json.Marshal(map[string]any{"id": id, "type": "message", "role": "assistant", "model": model, "content": blocks,
		"stop_reason": stop, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": u.In, "output_tokens": u.Out, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}})
	return b
}
