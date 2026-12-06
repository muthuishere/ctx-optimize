package proxy

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
)

// Recorder wraps a Backend and stores every model exchange as a tape exchange. It stores no
// request header and no request body: only the derived key and the normalised tool results.
type Recorder struct {
	Next Backend
	Norm *tape.Normalizer

	mu sync.Mutex
	ex []tape.Exchange
}

// Serve implements Backend.
func (r *Recorder) Serve(c *Call) (*Reply, error) {
	rep, err := r.Next.Serve(c)
	if err != nil || rep == nil {
		return rep, err
	}
	e := tape.Exchange{Key: c.Key, Method: c.Method, Path: c.Path, Status: rep.Status, Header: map[string]string{}}
	for _, h := range tape.KeepHeaders {
		if v, ok := rep.Header[h]; ok && v != "" {
			e.Header[h] = v
		}
	}
	for _, ch := range rep.Chunks {
		e.Chunks = append(e.Chunks, tape.Chunk{DelayMs: ch.DelayMs, Data: r.Norm.ApplyRoots(tape.Scrub(ch.Data))})
	}
	for _, t := range c.Req.ToolResults {
		e.ToolResults = append(e.ToolResults, r.Norm.Apply(tape.Scrub(t)))
	}
	for _, cl := range c.Note.Calls {
		e.Calls = append(e.Calls, tape.Call{ID: cl.ID, Name: cl.Name, Input: r.Norm.ApplyRoots(tape.Scrub(cl.Input))})
	}
	r.mu.Lock()
	r.ex = append(r.ex, e)
	r.mu.Unlock()
	return rep, nil
}

// Tape returns what was recorded so far.
func (r *Recorder) Tape(h tape.Header) *tape.Tape {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &tape.Tape{Header: h, Exchanges: append([]tape.Exchange(nil), r.ex...)}
}

// HTTPUpstream forwards a model call to another server. In this slice it only ever accepts a
// LOOPBACK base URL (a local simulator): recording from a real model is owner-gated and refused.
type HTTPUpstream struct {
	base   string
	client *http.Client
}

// NewHTTPUpstream validates that base is a loopback http URL.
func NewHTTPUpstream(base string) (*HTTPUpstream, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("upstream %q is not a URL", base)
	}
	if u.Scheme != "http" {
		return nil, fmt.Errorf("upstream %q: only plain http to loopback is allowed (recording from a real model is not enabled)", base)
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if !(host == "localhost" || (ip != nil && ip.IsLoopback())) {
		return nil, fmt.Errorf("upstream host %q is not loopback: recording from a non-local upstream is refused (owner-gated follow-up)", host)
	}
	return &HTTPUpstream{base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 60 * time.Second}}, nil
}

// Serve implements Backend. Request headers are forwarded, never stored.
func (u *HTTPUpstream) Serve(c *Call) (*Reply, error) {
	req, err := http.NewRequest(c.Method, u.base+c.Path, bytes.NewReader(c.Body))
	if err != nil {
		return nil, err
	}
	for k, vs := range c.Header {
		switch http.CanonicalHeaderKey(k) {
		case "Accept-Encoding", "Connection", "Content-Length", "Upgrade":
			continue
		}
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upstream: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	rep := &Reply{Status: resp.StatusCode, Header: map[string]string{}}
	for _, h := range tape.KeepHeaders {
		if v := resp.Header.Get(h); v != "" {
			rep.Header[h] = v
		}
	}
	s := string(b)
	if strings.HasPrefix(rep.Header["Content-Type"], "text/event-stream") {
		for s != "" { // one chunk per SSE event
			i := strings.Index(s, "\n\n")
			if i < 0 {
				rep.Chunks = append(rep.Chunks, tape.Chunk{Data: s})
				break
			}
			rep.Chunks = append(rep.Chunks, tape.Chunk{Data: s[:i+2]})
			s = s[i+2:]
		}
	} else {
		rep.Chunks = []tape.Chunk{{Data: s}}
	}
	return rep, nil
}
