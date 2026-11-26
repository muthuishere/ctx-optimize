package delegate

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/model"
)

// mock is a scripted OpenAI-compatible chat endpoint: no real model, no spend.
type mock struct {
	t      *testing.T
	mu     sync.Mutex
	bodies []string
	step   func(n int, body string) (status int, resp string, delay time.Duration)
	srv    *httptest.Server
}

func newMock(t *testing.T, step func(n int, body string) (int, string, time.Duration)) *mock {
	m := &mock{t: t, step: step}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.bodies = append(m.bodies, string(b))
		n := len(m.bodies) - 1
		m.mu.Unlock()
		status, resp, delay := step(n, string(b))
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mock) all() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.Join(m.bodies, "\n")
}
func (m *mock) calls() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.bodies) }

// toolCall builds a chat-completion response asking for one tool call.
func toolCall(name string, args map[string]any, prompt, completion int) string {
	a, _ := json.Marshal(args)
	return rawToolCall(name, string(a), prompt, completion)
}
func rawToolCall(name, argJSON string, prompt, completion int) string {
	arg, _ := json.Marshal(argJSON)
	return fmt.Sprintf(`{"choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c%d","type":"function","function":{"name":%q,"arguments":%s}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`,
		time.Now().UnixNano()%100000, name, string(arg), prompt, completion)
}
func final(text string, prompt, completion int) string {
	t, _ := json.Marshal(text)
	return fmt.Sprintf(`{"choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, string(t), prompt, completion)
}

// script plays responses in order, then repeats the last.
func script(resps ...string) func(int, string) (int, string, time.Duration) {
	return func(n int, _ string) (int, string, time.Duration) {
		if n >= len(resps) {
			n = len(resps) - 1
		}
		return 200, resps[n], 0
	}
}

func worker(base string, mod func(*model.Worker)) *model.Worker {
	w := &model.Worker{Section: model.Section{BaseURL: base, Style: "openai", Model: "mock"}}
	if mod != nil {
		mod(w)
	}
	return w
}
