package proxy

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

// Replay is a Backend that serves a tape with NO upstream. It is strict: a model request with no
// fixture is an HTTP 599 and a problem; a request past the recorded count for its key is a
// problem; with StrictToolResults a tool result that differs from the recorded (normalised) one
// is a problem; fixtures never consumed are reported by Unconsumed.
type Replay struct {
	Tape *tape.Tape
	// StrictToolResults compares the normalised tool-result text with the recording.
	StrictToolResults bool
	Norm              *tape.Normalizer

	mu     sync.Mutex
	byKey  map[string][]int
	cursor map[string]int
}

// NewReplay indexes a tape.
func NewReplay(t *tape.Tape, strict bool, norm *tape.Normalizer) *Replay {
	r := &Replay{Tape: t, StrictToolResults: strict, Norm: norm, byKey: map[string][]int{}, cursor: map[string]int{}}
	for i, e := range t.Exchanges {
		r.byKey[e.Key] = append(r.byKey[e.Key], i)
	}
	return r
}

// Serve implements Backend.
func (r *Replay) Serve(c *Call) (*Reply, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idxs := r.byKey[c.Key]
	cur := r.cursor[c.Key]
	if cur >= len(idxs) {
		why := "no fixture"
		if len(idxs) > 0 {
			why = fmt.Sprintf("all %d fixture(s) already consumed", len(idxs))
		}
		c.Note.Problem = fmt.Sprintf("miss: %s for key %q (model call #%d)", why, c.Key, c.N)
		return replayFailure(fmt.Sprintf("e2e replay: %s for key %q", why, c.Key)), nil
	}
	e := r.Tape.Exchanges[idxs[cur]]
	if r.StrictToolResults && len(e.ToolResults) > 0 {
		got := make([]string, len(c.Req.ToolResults))
		for i, t := range c.Req.ToolResults {
			got[i] = r.Norm.Apply(t)
		}
		if d := diffResults(e.ToolResults, got); d != "" {
			c.Note.Problem = fmt.Sprintf("mismatch: tool result differs from the recording at fixture #%d (key %q): %s", idxs[cur], c.Key, d)
			return replayFailure("e2e replay: tool result differs from the recording"), nil
		}
	}
	r.cursor[c.Key] = cur + 1
	c.Note.Reply, c.Note.FixtureIndex = "fixture", idxs[cur]
	for _, cl := range e.Calls {
		c.Note.Calls = append(c.Note.Calls, CallRef{ID: cl.ID, Name: cl.Name, Input: r.Norm.Expand(cl.Input)})
	}
	var sb strings.Builder
	for _, ch := range e.Chunks {
		sb.WriteString(ch.Data)
	}
	if u, ok := wire.ScanUsage(sb.String()); ok {
		c.Note.Usage = &u // the usage the RECORDED model reported, so usage assertions work in replay
	}
	chunks := make([]tape.Chunk, len(e.Chunks))
	for i, ch := range e.Chunks { // a recorded tool input naming a path inside the run: this run's root
		chunks[i] = tape.Chunk{DelayMs: ch.DelayMs, Data: r.Norm.Expand(ch.Data)}
	}
	return &Reply{Status: e.Status, Header: e.Header, Chunks: chunks}, nil
}

// replayFailure is the answer to a request the tape cannot serve: a 400 with x-should-retry:false,
// so the host fails fast instead of retrying a request that can never match (an early build
// answered 599 and OpenCode retried for 84 s). The run still FAILS through the Problem.
func replayFailure(msg string) *Reply {
	r := JSON(http.StatusBadRequest, fmt.Sprintf(`{"type":"error","error":{"type":"invalid_request_error","message":%q}}`, msg))
	r.Header["x-should-retry"] = "false"
	return r
}

func diffResults(want, got []string) string {
	if len(want) != len(got) {
		return fmt.Sprintf("recorded %d tool result(s), host sent %d", len(want), len(got))
	}
	if len(want) > 1 { // the results of PARALLEL calls: the host may send them in any order
		w, g := append([]string(nil), want...), append([]string(nil), got...)
		sort.Strings(w)
		sort.Strings(g)
		want, got = w, g
	}
	for i := range want {
		if want[i] == got[i] {
			continue
		}
		off := 0
		for off < len(want[i]) && off < len(got[i]) && want[i][off] == got[i][off] {
			off++
		}
		return fmt.Sprintf("result %d: recorded %d bytes, got %d bytes, first difference at byte %d", i, len(want[i]), len(got[i]), off)
	}
	return ""
}

// Unconsumed lists the fixtures the run never asked for (a replay run must consume them all).
func (r *Replay) Unconsumed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for k, idxs := range r.byKey {
		for i := r.cursor[k]; i < len(idxs); i++ {
			out = append(out, fmt.Sprintf("fixture #%d %q", idxs[i], k))
		}
	}
	sort.Strings(out)
	return out
}
