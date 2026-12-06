// Package proxy is the explicit localhost base-URL reverse proxy every host talks to. It owns
// the parts that must be identical for every backend: request projection and logging (header
// NAMES only, never values), credential checking, non-model stubs, fault injection, strict miss
// handling. What answers a model request is a Backend: the scripted simulator, a tape replay
// (no upstream at all) or a recorder in front of another backend.
package proxy

import (
	"net/http"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

// Note is what a backend reports about one call, for the request log.
type Note struct {
	Reply        string      // "text", "tool_use:<name>", "fixture"
	Usage        *wire.Usage // usage the scripted model reported
	FixtureIndex int
	Problem      string // a failure the run must report (a replay miss, a strict mismatch)
	// Calls are the tool calls this reply asks for (ids the host must answer); Thread names the
	// scripted conversation that answered ("" = main agent).
	Calls  []CallRef
	Thread string
}

// CallRef is one tool call a reply carried.
type CallRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input string `json:"input,omitempty"` // the call's arguments as JSON (bounded)
}

// Call is one model request handed to a Backend.
type Call struct {
	N      int // 1-based ordinal of this model call in the run
	Method string
	Path   string
	Header http.Header // backends must never log or store header values
	Body   []byte
	Req    wire.Request
	Key    string
	Note   *Note
}

// Stub answers non-model traffic (model list, token count, websocket probe, anything else).
func (c *Call) Stub() *Reply { return StubFor(c.Method, c.Path, false) }

// Reply is a complete backend answer, emitted by the proxy chunk by chunk.
type Reply struct {
	Status int
	Header map[string]string
	Chunks []tape.Chunk
}

// Backend answers model calls.
type Backend interface {
	Serve(c *Call) (*Reply, error)
}

// JSON builds a one-chunk JSON reply.
func JSON(status int, body string) *Reply {
	return &Reply{Status: status, Header: map[string]string{"Content-Type": "application/json"}, Chunks: []tape.Chunk{{Data: body}}}
}

// SSE builds a streaming reply: one chunk per event.
func SSE(_ wire.Kind, events []string) *Reply {
	r := &Reply{Status: 200, Header: map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache"}}
	for _, e := range events {
		r.Chunks = append(r.Chunks, tape.Chunk{Data: e})
	}
	return r
}

// StubFor is the answer for traffic that is not a model call.
func StubFor(method, path string, ws bool) *Reply {
	switch {
	case ws:
		return JSON(http.StatusUpgradeRequired, `{"error":"upgrade required"}`) // hosts that try a websocket fall back to SSE
	case method == http.MethodPost && strings.Contains(path, "count_tokens"):
		return JSON(200, `{"input_tokens":1234}`)
	case method == http.MethodGet && strings.HasSuffix(path, "/api-key"): // xAI key introspection (Grok checks it at start)
		return JSON(200, `{"api_key_id":"e2e-key","name":"e2e","redacted_api_key":"fake****","user_id":"e2e-user","team_id":"e2e-team","acls":["api-key:model:*","api-key:endpoint:*"],"api_key_blocked":false,"api_key_disabled":false,"team_blocked":false}`)
	case method == http.MethodGet && (strings.HasSuffix(path, "/models") || strings.Contains(path, "/models?")):
		return JSON(200, `{"object":"list","data":[],"models":[],"has_more":false}`)
	}
	return JSON(404, `{"error":"e2e: no stub for this path"}`)
}

// Record is one entry of the request log. It holds no header value and no request body.
type Record struct {
	N               int          `json:"n"`
	Loop            int          `json:"loop,omitempty"`          // position among agent-loop requests (0 = side call)
	StartMs         int64        `json:"start_unix_ms,omitempty"` // wall clock when the request arrived (trace ordering)
	Thread          string       `json:"thread,omitempty"`        // scripted conversation that answered ("" = main)
	FirstUserSHA    string       `json:"first_user_sha256,omitempty"`
	Calls           []CallRef    `json:"calls,omitempty"` // tool calls the reply asked for
	ToolResultIDs   []string     `json:"tool_result_ids,omitempty"`
	Images          []wire.Image `json:"images,omitempty"`
	Side            bool         `json:"side_call,omitempty"`
	Method          string       `json:"method"`
	Path            string       `json:"path"`
	Key             string       `json:"key"`
	Model           bool         `json:"model_call"`
	Wire            string       `json:"wire,omitempty"`
	ModelName       string       `json:"model,omitempty"`
	Stream          bool         `json:"stream,omitempty"`
	NTools          int          `json:"n_tools,omitempty"`
	ToolNames       []string     `json:"tool_names,omitempty"`
	NMessages       int          `json:"n_messages,omitempty"`
	ToolResultBytes []int        `json:"tool_result_bytes,omitempty"`
	ToolResults     []string     `json:"tool_results,omitempty"` // normalised, capped
	HeaderNames     []string     `json:"header_names,omitempty"`
	CredDummy       bool         `json:"cred_dummy"`
	CredForeign     bool         `json:"cred_foreign,omitempty"`
	Fault           string       `json:"fault,omitempty"`
	Status          int          `json:"status"`
	Reply           string       `json:"reply,omitempty"`
	Usage           *Usage       `json:"usage,omitempty"`
	ResponseBytes   int          `json:"response_bytes,omitempty"`
	DurationMs      int64        `json:"duration_ms"`
	ClientGaveUpMs  int64        `json:"client_gave_up_after_ms,omitempty"`
	ProbeHits       []string     `json:"probe_hits,omitempty"` // configured substrings found in the request body (the body itself is never kept)
}

// Usage mirrors wire.Usage in the log.
type Usage struct {
	In  int `json:"in"`
	Out int `json:"out"`
}

// Problem is a failure the proxy found on its own (the run must fail).
type Problem struct {
	Kind   string `json:"kind"` // miss | mismatch | unconsumed | foreign-credential | backend-error
	Detail string `json:"detail"`
}
