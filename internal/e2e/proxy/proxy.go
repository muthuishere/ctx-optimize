package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

// maxLoggedToolResult caps the tool-result text kept per log record (the byte count is exact).
const maxLoggedToolResult = 256 << 10

// Config configures a Proxy.
type Config struct {
	Backend Backend
	Faults  []Fault
	// Timing replays recorded inter-chunk delays (otherwise chunks are written back to back).
	Timing bool
	// Norm normalises tool results before they are logged or compared.
	Norm *tape.Normalizer
	// Probes are substrings searched in every model request body; the hits are logged, the body is not.
	Probes []string
	// Threads are the scripted subagent markers: a request whose first user message contains one
	// is keyed with "thread=<marker>", so a subagent's requests never consume the main agent's fixtures.
	Threads []string
}

// Proxy is the http.Handler a host's base URL points at.
type Proxy struct {
	cfg Config

	mu       sync.Mutex
	modelN   int
	loopN    int // agent-loop model requests (side calls excluded): what a fault's N counts
	records  []Record
	problems []Problem
}

// New returns a proxy.
func New(cfg Config) *Proxy { return &Proxy{cfg: cfg} }

// Records returns a copy of the request log.
func (p *Proxy) Records() []Record {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Record(nil), p.records...)
}

// Problems returns the failures found so far.
func (p *Proxy) Problems() []Problem {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Problem(nil), p.problems...)
}

func (p *Proxy) problem(kind, detail string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, q := range p.problems { // a host retrying the same bad request is one problem, not twelve
		if q.Kind == kind && q.Detail == detail {
			return
		}
	}
	p.problems = append(p.problems, Problem{kind, detail})
}

func (p *Proxy) add(r Record) {
	p.mu.Lock()
	p.records = append(p.records, r)
	p.mu.Unlock()
}

var credHeaders = []string{"X-Api-Key", "Authorization", "Api-Key", "X-Goog-Api-Key"}

// credState inspects credential headers WITHOUT keeping or returning any value.
func credState(h http.Header) (dummy, foreign bool) {
	for _, k := range credHeaders {
		v := strings.TrimSpace(h.Get(k))
		if v == "" {
			continue
		}
		v = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(v, "Bearer "), "bearer "))
		if v == e2e.DummyKey {
			dummy = true
		} else {
			foreign = true
		}
	}
	return
}

func headerNames(h http.Header) []string {
	var out []string
	for k := range h {
		out = append(out, strings.ToLower(k))
	}
	sort.Strings(out)
	return out
}

// ServeHTTP implements http.Handler.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	ws := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	rec := Record{Method: r.Method, Path: r.URL.Path, HeaderNames: headerNames(r.Header), StartMs: start.UnixMilli()}
	rec.CredDummy, rec.CredForeign = credState(r.Header)
	if rec.CredForeign {
		p.problem("foreign-credential", fmt.Sprintf("request %s %s carried a credential that is not the dummy key (value not printed)", r.Method, r.URL.Path))
	}

	var rq wire.Request
	model := wire.IsModelCall(r.Method, r.URL.Path)
	if model {
		var err error
		if rq, err = wire.Parse(r.URL.Path, body); err != nil {
			model = false // a non-JSON POST on a model path is answered like any non-model traffic
		}
	}
	rec.Key = wire.Key(r.Method, r.URL.Path, rq, ws)
	for _, th := range p.cfg.Threads {
		if model && th != "" && strings.Contains(rq.FirstUser, th) {
			rec.Key += " thread=" + th
			rec.Thread = th
			break
		}
	}
	if !model {
		rep := StubFor(r.Method, r.URL.Path, ws)
		rec.Status = rep.Status
		rec.Reply = "stub"
		rec.ResponseBytes = p.emit(w, r, rep, -1)
		rec.DurationMs = time.Since(start).Milliseconds()
		p.add(rec)
		return
	}

	p.mu.Lock()
	p.modelN++
	n, loop := p.modelN, 0
	if !rq.Side {
		p.loopN++
		loop = p.loopN
	}
	p.mu.Unlock()
	rec.N, rec.Loop, rec.Side, rec.Model, rec.Wire = n, loop, rq.Side, true, string(rq.Wire)
	rec.ModelName, rec.Stream, rec.NTools, rec.NMessages = rq.Model, rq.Stream, len(rq.Tools), rq.NMessages
	rec.ToolNames = rq.ToolNames()
	rec.ToolResultIDs, rec.Images = rq.ToolResultIDs, rq.Images
	if rq.FirstUser != "" {
		rec.FirstUserSHA = sha(rq.FirstUser)
	}
	for _, pr := range p.cfg.Probes {
		esc, _ := json.Marshal(pr)
		if bytes.Contains(body, []byte(pr)) || bytes.Contains(body, esc[1:len(esc)-1]) {
			rec.ProbeHits = append(rec.ProbeHits, pr)
		}
	}
	for _, tr := range rq.ToolResults {
		rec.ToolResultBytes = append(rec.ToolResultBytes, len(tr))
		nt := p.cfg.Norm.Apply(tr)
		if len(nt) > maxLoggedToolResult {
			nt = nt[:maxLoggedToolResult]
		}
		rec.ToolResults = append(rec.ToolResults, nt)
	}

	var f *Fault
	for i := range p.cfg.Faults {
		if loop > 0 && p.cfg.Faults[i].N == loop {
			f = &p.cfg.Faults[i]
		}
	}
	if f != nil {
		rec.Fault = f.String()
		switch f.Kind {
		case "429", "500", "503", "529":
			code, _ := strconv.Atoi(f.Kind)
			rep := &Reply{Status: code, Header: map[string]string{"Content-Type": "application/json", "Retry-After": "0"},
				Chunks: []tape.Chunk{{Data: fmt.Sprintf(`{"type":"error","error":{"type":"injected_fault","message":"injected %d"}}`, code)}}}
			rec.Status = code
			rec.ResponseBytes = p.emit(w, r, rep, -1)
			rec.DurationMs = time.Since(start).Milliseconds()
			p.add(rec)
			return
		case "stall": // headers sent, then silence until the client gives up
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			<-r.Context().Done()
			rec.Status = 200
			rec.ClientGaveUpMs = time.Since(start).Milliseconds()
			rec.DurationMs = rec.ClientGaveUpMs
			p.add(rec)
			return
		}
	}

	note := &Note{}
	call := &Call{N: n, Method: r.Method, Path: r.URL.Path, Header: r.Header, Body: body, Req: rq, Key: rec.Key, Note: note}
	var rep *Reply
	var err error
	if p.cfg.Backend == nil {
		err = fmt.Errorf("proxy: no backend configured")
	} else {
		rep, err = p.cfg.Backend.Serve(call)
	}
	if err != nil {
		p.problem("backend-error", err.Error())
		rep = JSON(500, fmt.Sprintf(`{"error":%q}`, "e2e: "+err.Error()))
	}
	if note.Problem != "" {
		p.problem(problemKind(note.Problem), note.Problem)
	}
	rec.Status, rec.Reply = rep.Status, note.Reply
	if note.Thread != "" {
		rec.Thread = note.Thread
	}
	rec.Calls = note.Calls
	if len(rec.Calls) == 0 && rep.Status == 200 {
		rec.Calls = callsIn(rep)
	}
	if note.Usage != nil {
		rec.Usage = &Usage{In: note.Usage.In, Out: note.Usage.Out}
	}
	cut, abort := -1, false
	if f != nil {
		switch f.Kind {
		case "truncate":
			cut, abort = f.Arg, true
		case "broken":
			rep = breakStream(rep)
		}
	}
	rec.ResponseBytes = p.emit(w, r, rep, cut)
	rec.DurationMs = time.Since(start).Milliseconds()
	p.add(rec)
	if abort {
		panic(http.ErrAbortHandler) // drop the connection mid-stream, no terminating chunk
	}
}

var callIDRe = regexp.MustCompile(`"(?:id|call_id)"\s*:\s*"(call_[A-Za-z0-9_]+)"`)

// callsIn finds the tool-call ids a reply carries (a replayed fixture has no Note.Calls).
func callsIn(r *Reply) []CallRef {
	var out []CallRef
	seen := map[string]bool{}
	for _, c := range r.Chunks {
		for _, m := range callIDRe.FindAllStringSubmatch(c.Data, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, CallRef{ID: m[1]})
			}
		}
	}
	return out
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func problemKind(s string) string {
	switch {
	case strings.HasPrefix(s, "mismatch"):
		return "mismatch"
	case strings.HasPrefix(s, "miss"):
		return "miss"
	}
	return "backend-error"
}

// breakStream keeps the first chunk, then a malformed JSON event, and ends the stream.
func breakStream(r *Reply) *Reply {
	out := *r
	out.Chunks = nil
	if len(r.Chunks) > 0 {
		out.Chunks = append(out.Chunks, r.Chunks[0])
	}
	out.Chunks = append(out.Chunks, tape.Chunk{Data: "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{broken\n\n"})
	return &out
}

// emit writes a reply and returns the bytes written. cut >= 0 stops after that many body bytes.
func (p *Proxy) emit(w http.ResponseWriter, r *http.Request, rep *Reply, cut int) int {
	for k, v := range rep.Header {
		w.Header().Set(k, v)
	}
	w.WriteHeader(rep.Status)
	fl, _ := w.(http.Flusher)
	sent := 0
	for _, c := range rep.Chunks {
		if p.cfg.Timing && c.DelayMs > 0 {
			select {
			case <-time.After(time.Duration(c.DelayMs) * time.Millisecond):
			case <-r.Context().Done():
				return sent
			}
		}
		data := c.Data
		if cut >= 0 && sent+len(data) > cut {
			data = data[:max(0, cut-sent)]
			_, _ = io.WriteString(w, data)
			sent += len(data)
			if fl != nil {
				fl.Flush()
			}
			return sent
		}
		_, _ = io.WriteString(w, data)
		sent += len(data)
		if fl != nil {
			fl.Flush()
		}
	}
	return sent
}

// Fault is an injected failure on the N-th (1-based) agent-loop model request; side calls (titles,
// summaries: see wire.Request.Side) are not counted, so the fault always hits the agent loop.
type Fault struct {
	Kind string `json:"kind"` // 429 | 500 | 503 | 529 | stall | truncate | broken
	N    int    `json:"n"`
	Arg  int    `json:"arg,omitempty"` // truncate: bytes before the cut
}

func (f Fault) String() string {
	if f.Kind == "truncate" {
		return fmt.Sprintf("truncate@%d:%d", f.N, f.Arg)
	}
	return fmt.Sprintf("%s@%d", f.Kind, f.N)
}

// ParseFaults parses "429@1,truncate@1:300,stall@2,broken@1".
func ParseFaults(s string) ([]Fault, error) {
	var out []Fault
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kind, rest, ok := strings.Cut(part, "@")
		if !ok {
			return nil, fmt.Errorf("fault %q: want kind@N", part)
		}
		nS, argS, _ := strings.Cut(rest, ":")
		n, err := strconv.Atoi(nS)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("fault %q: N must be a positive integer", part)
		}
		f := Fault{Kind: kind, N: n}
		switch kind {
		case "429", "500", "503", "529", "stall", "broken":
		case "truncate":
			if f.Arg, err = strconv.Atoi(argS); err != nil || f.Arg < 0 {
				return nil, fmt.Errorf("fault %q: truncate needs :BYTES", part)
			}
		default:
			return nil, fmt.Errorf("fault %q: unknown kind (429, 500, 503, 529, stall, truncate, broken)", part)
		}
		out = append(out, f)
	}
	return out, nil
}
