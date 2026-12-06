// Package wire holds the protocol knowledge the engine needs about model requests and
// responses: which wire a path speaks, the projection of a request (tools offered, tool results
// sent back, model, stream flag), and the match key used by replay.
package wire

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Kind names a model wire protocol.
type Kind string

const (
	Anthropic Kind = "anthropic-messages"
	Responses Kind = "openai-responses"
	Chat      Kind = "openai-chat"
	Gemini    Kind = "gemini-generate" // models/<m>:streamGenerateContent | :generateContent (Antigravity gateway)
	Unknown   Kind = ""
)

// Detect maps a request path to its wire.
func Detect(path string) Kind {
	p := strings.TrimRight(path, "/")
	switch {
	case strings.HasSuffix(p, ":streamGenerateContent") || strings.HasSuffix(p, ":generateContent"):
		return Gemini
	case strings.HasSuffix(p, "/messages"):
		return Anthropic
	case strings.HasSuffix(p, "/responses"):
		return Responses
	case strings.HasSuffix(p, "/chat/completions"):
		return Chat
	}
	return Unknown
}

// Tool is one tool the host offered the model.
type Tool struct {
	Name   string
	Schema map[string]any // JSON schema of its arguments (may be nil)
}

// Request is the projection of one model request.
type Request struct {
	Wire        Kind
	Model       string
	Stream      bool
	Tools       []Tool
	ToolResults []string // text of every tool result in the conversation so far, in order
	NMessages   int
	// Side marks a side call (session title, summary): at most one tool offered. Every measured agent
	// loop offers its whole toolset (claude 12, codex 9, copilot 19, opencode 12, grok 25, agy 15 on
	// 2026-12-06); title calls offer 0 or 1. Faults count agent-loop requests only.
	Side bool
}

// IsModelCall reports whether method+path is a model generation call (a POST on a known wire).
func IsModelCall(method, path string) bool {
	return method == http.MethodPost && Detect(path) != Unknown
}

// Parse projects a request body. A body that is not JSON yields an error.
func Parse(path string, body []byte) (rq Request, err error) {
	rq = Request{Wire: Detect(path)}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return rq, fmt.Errorf("wire: request body is not JSON: %v", err)
	}
	rq.Model, _ = m["model"].(string)
	rq.Stream, _ = m["stream"].(bool)
	defer func() { rq.Side = len(rq.Tools) <= 1 }()
	if rq.Wire == Gemini {
		parseGemini(path, m, &rq)
		return rq, nil
	}
	if ts, ok := m["tools"].([]any); ok {
		for _, t := range ts {
			to, _ := t.(map[string]any)
			if to == nil {
				continue
			}
			tool := Tool{}
			tool.Name, _ = to["name"].(string)
			if s, ok := to["input_schema"].(map[string]any); ok {
				tool.Schema = s
			} else if s, ok := to["parameters"].(map[string]any); ok {
				tool.Schema = s
			}
			if fn, ok := to["function"].(map[string]any); ok { // OpenAI chat
				tool.Name, _ = fn["name"].(string)
				tool.Schema, _ = fn["parameters"].(map[string]any)
			}
			if tool.Name == "" {
				if ty, _ := to["type"].(string); ty != "" {
					tool.Name = ty // e.g. Responses "local_shell"
				}
			}
			rq.Tools = append(rq.Tools, tool)
		}
	}
	if msgs, ok := m["messages"].([]any); ok {
		rq.NMessages = len(msgs)
		for _, mm := range msgs {
			mo, _ := mm.(map[string]any)
			if mo == nil {
				continue
			}
			if mo["role"] == "tool" { // OpenAI chat
				rq.ToolResults = append(rq.ToolResults, textOf(mo["content"]))
			}
			if c, ok := mo["content"].([]any); ok {
				for _, b := range c {
					if bo, ok := b.(map[string]any); ok && bo["type"] == "tool_result" { // Anthropic
						rq.ToolResults = append(rq.ToolResults, textOf(bo["content"]))
					}
				}
			}
		}
	}
	if in, ok := m["input"].([]any); ok { // Responses
		rq.NMessages = len(in)
		for _, it := range in {
			io, _ := it.(map[string]any)
			if io == nil {
				continue
			}
			if t, _ := io["type"].(string); t == "function_call_output" || t == "custom_tool_call_output" {
				rq.ToolResults = append(rq.ToolResults, textOf(io["output"]))
			}
		}
	}
	return rq, nil
}

// parseGemini projects a Gemini generateContent request: the model and the stream flag live in
// the path, tools are functionDeclarations, tool results are functionResponse parts.
func parseGemini(path string, m map[string]any, rq *Request) {
	name := path[strings.LastIndex(path, "/")+1:]
	model, method, _ := strings.Cut(name, ":")
	rq.Model, rq.Stream = model, method == "streamGenerateContent"
	if ts, ok := m["tools"].([]any); ok {
		for _, t := range ts {
			to, _ := t.(map[string]any)
			fds, _ := to["functionDeclarations"].([]any)
			for _, fd := range fds {
				fo, _ := fd.(map[string]any)
				if fo == nil {
					continue
				}
				tool := Tool{}
				tool.Name, _ = fo["name"].(string)
				if s, ok := fo["parameters"].(map[string]any); ok {
					tool.Schema = s
				} else if s, ok := fo["parametersJsonSchema"].(map[string]any); ok {
					tool.Schema = s
				}
				rq.Tools = append(rq.Tools, tool)
			}
		}
	}
	cs, _ := m["contents"].([]any)
	rq.NMessages = len(cs)
	for _, c := range cs {
		co, _ := c.(map[string]any)
		parts, _ := co["parts"].([]any)
		for _, p := range parts {
			po, _ := p.(map[string]any)
			if fr, ok := po["functionResponse"].(map[string]any); ok {
				rq.ToolResults = append(rq.ToolResults, geminiResult(fr["response"]))
			}
		}
	}
}

// geminiResult flattens a functionResponse.response: the text of its usual output field when it
// has exactly one string field ({"output": "..."}, {"content": "..."}), else its JSON.
func geminiResult(v any) string {
	if o, ok := v.(map[string]any); ok && len(o) == 1 {
		for _, x := range o {
			if s, ok := x.(string); ok {
				return s
			}
		}
	}
	return textOf(v)
}

// textOf flattens a tool-result payload (string, or a list of {type:text,text}) into text.
func textOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		var sb strings.Builder
		for _, e := range x {
			if eo, ok := e.(map[string]any); ok {
				if t, ok := eo["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return sb.String()
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

var (
	inTokRe  = regexp.MustCompile(`"(?:input_tokens|prompt_tokens|promptTokenCount)"\s*:\s*(\d+)`)
	outTokRe = regexp.MustCompile(`"(?:output_tokens|completion_tokens|candidatesTokenCount)"\s*:\s*(\d+)`)
)

// ScanUsage reads the usage out of a response body or SSE event text: the FIRST input_tokens (the
// message_start / response.completed value) and the LAST output_tokens (the final delta).
func ScanUsage(s string) (Usage, bool) {
	in := inTokRe.FindStringSubmatch(s)
	if in == nil {
		return Usage{}, false
	}
	u := Usage{}
	u.In, _ = strconv.Atoi(in[1])
	if all := outTokRe.FindAllStringSubmatch(s, -1); len(all) > 0 {
		u.Out, _ = strconv.Atoi(all[len(all)-1][1])
	}
	return u, true
}

// ToolNames returns the offered tool names, sorted.
func (r Request) ToolNames() []string {
	var out []string
	for _, t := range r.Tools {
		out = append(out, t.Name)
	}
	sort.Strings(out)
	return out
}

// Key is the replay match key: a conversation POSITION that ignores everything volatile
// (ids, timestamps, system prompt, cwd, tool schemas): method, path, whether tools were
// offered, and how many tool results the conversation already holds.
func Key(method, path string, rq Request, wsUpgrade bool) string {
	if method != http.MethodPost {
		k := method + " " + path
		if wsUpgrade {
			k += " upgrade=websocket"
		}
		return k
	}
	return fmt.Sprintf("POST %s tools=%t tool_results=%d", path, len(rq.Tools) > 0, len(rq.ToolResults))
}
