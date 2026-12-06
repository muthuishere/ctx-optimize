// Package wire holds the protocol knowledge the engine needs about model requests and
// responses: which wire a path speaks, the projection of a request (tools offered, tool results
// sent back, model, stream flag), and the match key used by replay.
package wire

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif" // image.DecodeConfig for tool-result images
	_ "image/jpeg"
	_ "image/png"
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
	// ToolResultIDs are the tool-call ids the results answer (same order; "" when the wire has none).
	ToolResultIDs []string
	// FirstUser is the text of the first user message (capped): it names which conversation
	// (main agent or a subagent) a request belongs to.
	FirstUser string
	// Images are the images inside tool results (metadata only; the bytes are never kept).
	Images    []Image
	NMessages int
	// Side marks a side call (session title, summary): at most one tool offered. Every measured agent
	// loop offers its whole toolset (claude 12, codex 9, copilot 19, opencode 12, grok 25, agy 15 on
	// 2026-12-06); title calls offer 0 or 1. Faults count agent-loop requests only.
	Side bool
}

// Image is the metadata of one image a tool result carried.
type Image struct {
	ToolResult int    `json:"tool_result"` // index into ToolResults
	MediaType  string `json:"media_type"`
	Bytes      int    `json:"bytes"`
	SHA256     string `json:"sha256"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
}

const firstUserCap = 4096

func imageOf(idx int, mediaType, b64 string) (Image, bool) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return Image{}, false
	}
	sum := sha256.Sum256(raw)
	im := Image{ToolResult: idx, MediaType: mediaType, Bytes: len(raw), SHA256: hex.EncodeToString(sum[:])}
	if cfg, _, err := image.DecodeConfig(strings.NewReader(string(raw))); err == nil {
		im.Width, im.Height = cfg.Width, cfg.Height
	}
	return im, true
}

// dataURL splits "data:image/png;base64,AAAA".
func dataURL(s string) (mediaType, b64 string, ok bool) {
	rest, found := strings.CutPrefix(s, "data:")
	if !found {
		return "", "", false
	}
	head, data, found := strings.Cut(rest, ",")
	if !found || !strings.HasSuffix(head, ";base64") {
		return "", "", false
	}
	return strings.TrimSuffix(head, ";base64"), data, true
}

// imagesIn finds image blocks in a tool-result payload (Anthropic image/source, OpenAI image_url /
// input_image data URLs, Gemini inlineData).
func imagesIn(idx int, v any) []Image {
	var out []Image
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case []any:
			for _, e := range t {
				walk(e)
			}
		case map[string]any:
			if src, ok := t["source"].(map[string]any); ok && t["type"] == "image" {
				mt, _ := src["media_type"].(string)
				data, _ := src["data"].(string)
				if im, ok := imageOf(idx, mt, data); ok {
					out = append(out, im)
				}
				return
			}
			if id, ok := t["inlineData"].(map[string]any); ok {
				mt, _ := id["mimeType"].(string)
				data, _ := id["data"].(string)
				if im, ok := imageOf(idx, mt, data); ok {
					out = append(out, im)
				}
				return
			}
			for _, k := range []string{"image_url", "url"} {
				var u string
				switch iu := t[k].(type) {
				case string:
					u = iu
				case map[string]any:
					u, _ = iu["url"].(string)
				}
				if mt, data, ok := dataURL(u); ok {
					if im, ok := imageOf(idx, mt, data); ok {
						out = append(out, im)
					}
					return
				}
			}
			for _, v := range t {
				walk(v)
			}
		}
	}
	walk(v)
	return out
}

func capText(s string) string {
	if len(s) > firstUserCap {
		return s[:firstUserCap]
	}
	return s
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
			if mo["role"] == "user" && rq.FirstUser == "" {
				rq.FirstUser = capText(textOf(mo["content"]))
			}
			if mo["role"] == "tool" { // OpenAI chat
				id, _ := mo["tool_call_id"].(string)
				rq.Images = append(rq.Images, imagesIn(len(rq.ToolResults), mo["content"])...)
				rq.ToolResults = append(rq.ToolResults, textOf(mo["content"]))
				rq.ToolResultIDs = append(rq.ToolResultIDs, id)
			}
			if c, ok := mo["content"].([]any); ok {
				for _, b := range c {
					if bo, ok := b.(map[string]any); ok && bo["type"] == "tool_result" { // Anthropic
						id, _ := bo["tool_use_id"].(string)
						rq.Images = append(rq.Images, imagesIn(len(rq.ToolResults), bo["content"])...)
						rq.ToolResults = append(rq.ToolResults, textOf(bo["content"]))
						rq.ToolResultIDs = append(rq.ToolResultIDs, id)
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
			if io["role"] == "user" && rq.FirstUser == "" {
				rq.FirstUser = capText(textOf(io["content"]))
			}
			if t, _ := io["type"].(string); t == "function_call_output" || t == "custom_tool_call_output" {
				id, _ := io["call_id"].(string)
				rq.Images = append(rq.Images, imagesIn(len(rq.ToolResults), io["output"])...)
				rq.ToolResults = append(rq.ToolResults, textOf(io["output"]))
				rq.ToolResultIDs = append(rq.ToolResultIDs, id)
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
		if co["role"] == "user" && rq.FirstUser == "" {
			var sb strings.Builder
			for _, p := range parts {
				if po, ok := p.(map[string]any); ok {
					if t, ok := po["text"].(string); ok {
						sb.WriteString(t)
					}
				}
			}
			rq.FirstUser = capText(sb.String())
		}
		for _, p := range parts {
			po, _ := p.(map[string]any)
			if fr, ok := po["functionResponse"].(map[string]any); ok {
				id, _ := fr["id"].(string)
				rq.Images = append(rq.Images, imagesIn(len(rq.ToolResults), fr["response"])...)
				rq.ToolResults = append(rq.ToolResults, geminiResult(fr["response"]))
				rq.ToolResultIDs = append(rq.ToolResultIDs, id)
			}
			if _, ok := po["inlineData"]; ok && len(rq.ToolResults) > 0 {
				rq.Images = append(rq.Images, imagesIn(len(rq.ToolResults)-1, po)...)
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
