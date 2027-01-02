package littlemodel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Func makes a Sut of a function that takes a state and an action and returns
// the next state.
func Func[S, A any](f func(S, A) (S, error)) Sut[S, A] { return &funcSut[S, A]{f: f} }

type funcSut[S, A any] struct {
	f     func(S, A) (S, error)
	state S
}

func (s *funcSut[S, A]) Reset(init S) error    { s.state = init; return nil }
func (s *funcSut[S, A]) Apply(a A) (err error) { s.state, err = s.f(s.state, a); return err }
func (s *funcSut[S, A]) Observe() (S, error)   { return s.state, nil }

// Program and HTTP speak one protocol. A request is {"op":"reset","state":S},
// {"op":"apply","action":A} or {"op":"observe"}. The reply is {} , or
// {"state":S} for observe, or {"error":"why"}.
type request struct {
	Op     string `json:"op"`
	State  any    `json:"state,omitempty"`
	Action any    `json:"action,omitempty"`
}

// call is the shared half of the two adapters.
type call func(body []byte) ([]byte, error)

func (c call) send(q request) (json.RawMessage, error) {
	body, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	line, err := c(body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", q.Op, err)
	}
	var reply struct {
		State json.RawMessage `json:"state"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		return nil, fmt.Errorf("%s: the reply is not JSON: %q", q.Op, line)
	}
	if reply.Error != "" {
		return nil, fmt.Errorf("%s: %s", q.Op, reply.Error)
	}
	return reply.State, nil
}

func observe[S any](c call) (s S, err error) {
	raw, err := c.send(request{Op: "observe"})
	if err != nil {
		return s, err
	}
	if raw == nil {
		return s, errors.New("observe: the reply has no state")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, fmt.Errorf("observe: the state does not fit the model: %w in %s", err, raw)
	}
	return s, nil
}

const patience = 10 * time.Second

// Program drives another program: one request per line on its stdin, one reply
// per line on its stdout. It is started when first needed. A program that dies
// or does not answer in time is an error, and the next Reset starts a new one.
type Program[S, A any] struct {
	Args    []string
	Dir     string
	Env     []string      // added to this process's environment
	Timeout time.Duration // per request; 0: 10s

	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	stderr *tail
}

func (p *Program[S, A]) Reset(s S) error {
	_, err := call(p.line).send(request{Op: "reset", State: s})
	return err
}

func (p *Program[S, A]) Apply(a A) error {
	_, err := call(p.line).send(request{Op: "apply", Action: a})
	return err
}

func (p *Program[S, A]) Observe() (S, error) { return observe[S](p.line) }

// Close ends the program: it closes stdin, waits a little, then kills.
func (p *Program[S, A]) Close() error {
	if p.cmd != nil {
		p.in.Close()
		p.end(2 * time.Second)
	}
	return nil
}

// end waits for the program to leave, killing it after the grace time, and
// forgets it. It never waits for more than a moment longer than that.
func (p *Program[S, A]) end(grace time.Duration) string {
	cmd, done := p.cmd, make(chan string, 1)
	p.cmd = nil
	go func() {
		cmd.Wait()
		done <- cmd.ProcessState.String()
	}()
	select {
	case how := <-done:
		return how
	case <-time.After(grace):
	}
	cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return "killed"
}

func (p *Program[S, A]) start() error {
	if len(p.Args) == 0 {
		return errors.New("Program.Args is empty")
	}
	cmd := exec.Command(p.Args[0], p.Args[1:]...)
	cmd.Dir, cmd.Env = p.Dir, append(os.Environ(), p.Env...)
	p.stderr = &tail{}
	cmd.Stderr, cmd.WaitDelay = p.stderr, time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	p.cmd, p.in, p.out = cmd, in, bufio.NewReader(out)
	return nil
}

// line sends one request line and reads one reply line. Blank lines are
// skipped; "\r\n" is as good as "\n".
func (p *Program[S, A]) line(body []byte) ([]byte, error) {
	if p.cmd == nil {
		if err := p.start(); err != nil {
			return nil, err
		}
	}
	type reply struct {
		line []byte
		err  error
	}
	got := make(chan reply, 1)
	in, out := p.in, p.out
	go func() {
		// a program that does not read blocks the write, so it is timed too
		if _, err := in.Write(append(body, '\n')); err != nil {
			got <- reply{nil, err}
			return
		}
		for {
			line, err := out.ReadBytes('\n')
			if line = bytes.TrimSpace(line); len(line) > 0 || err != nil {
				if len(line) > 0 {
					err = nil
				}
				got <- reply{line, err}
				return
			}
		}
	}()
	wait := p.Timeout
	if wait <= 0 {
		wait = patience
	}
	select {
	case r := <-got:
		if r.err == nil {
			return r.line, nil
		}
		how := p.end(time.Second)
		return nil, fmt.Errorf("the program is gone (%s): %v; stderr: %q", how, r.err, p.stderr.String())
	case <-time.After(wait):
		p.end(0)
		return nil, fmt.Errorf("no answer in %v; stderr: %q", wait, p.stderr.String())
	}
}

// tail keeps the end of what a program wrote to stderr.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 2000 {
		t.b = t.b[len(t.b)-2000:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// HTTP drives a service: every request is a POST of the protocol's JSON to URL.
type HTTP[S, A any] struct {
	URL     string
	Client  *http.Client  // default: http.DefaultClient
	Timeout time.Duration // per request; 0: 10s
}

func (h *HTTP[S, A]) Reset(s S) error {
	_, err := call(h.post).send(request{Op: "reset", State: s})
	return err
}

func (h *HTTP[S, A]) Apply(a A) error {
	_, err := call(h.post).send(request{Op: "apply", Action: a})
	return err
}

func (h *HTTP[S, A]) Observe() (S, error) { return observe[S](h.post) }

func (h *HTTP[S, A]) post(body []byte) ([]byte, error) {
	wait, client := h.Timeout, h.Client
	if wait <= 0 {
		wait = patience
	}
	if client == nil {
		client = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err == nil && res.StatusCode/100 != 2 {
		err = fmt.Errorf("status %d: %.500s", res.StatusCode, out)
	}
	return out, err
}
