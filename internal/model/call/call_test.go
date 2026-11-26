package call

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/model"
)

// mock serves both wires: System One (POST /v1/systemone) and OpenAI-style
// chat completions (POST /v1/chat/completions). It records the credential it
// was sent and counts requests.
type mock struct {
	*httptest.Server
	hits atomic.Int32
	auth atomic.Value // last Authorization header
}

func newMock(t *testing.T) *mock {
	m := &mock{}
	m.auth.Store("")
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.hits.Add(1)
		m.auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/systemone"):
			var req struct {
				Questions map[string]map[string]any `json:"questions"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			answers := map[string]any{}
			for k, q := range req.Questions {
				if q["type"] == "choice" {
					answers[k] = map[string]any{"type": "choice", "choice": "b",
						"probabilities": map[string]float64{"a": 0.1, "b": 0.8, "c": 0.1}, "confidence": 0.8}
				} else {
					answers[k] = map[string]any{"type": "noul", "noul": 0.93}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"model": "mock-dec", "answers": answers})
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			fmt.Fprint(w, `{"model":"mock-comp","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(m.Close)
	return m
}

func sec(url, model_ string) *model.Section {
	return &model.Section{BaseURL: url + "/v1", Style: "openai", Model: model_}
}

func TestDecideAgainstMock(t *testing.T) {
	m := newMock(t)
	ans, err := Decide(context.Background(), sec(m.URL, "m"), map[string]any{"x": 1}, []Question{
		{Name: "urgent", Instructions: "Is it urgent?"},
		{Name: "team", Instructions: "Which team?", Options: map[string]string{"a": "A", "b": "B", "c": "C"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ans) != 2 || ans[0].Name != "urgent" || ans[0].Band != "yes" || ans[1].Choice != "b" {
		t.Fatalf("answers = %+v", ans)
	}
	if got := m.auth.Load().(string); got != "" {
		t.Errorf("no credential configured, none may be sent; got %q", got)
	}
}

func TestCompleteAgainstMock(t *testing.T) {
	m := newMock(t)
	res, err := Complete(context.Background(), sec(m.URL, "m"), "say ok")
	if err != nil || res.Text != "ok" || res.Model != "m" {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestEachAPIWorksWithoutTheOther(t *testing.T) {
	m := newMock(t)
	if _, err := Complete(context.Background(), nil, "x"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("nil completion: %v", err)
	}
	if _, err := Decide(context.Background(), nil, "x", nil); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("nil decision: %v", err)
	}
	if m.hits.Load() != 0 {
		t.Fatalf("an unconfigured call must not touch the network (%d hits)", m.hits.Load())
	}
}

func TestEnvCredentialIsSentAndNeverLeaks(t *testing.T) {
	const secret = "sk-ENV-SECRET-123456"
	t.Setenv("CTXOPT_CALL_KEY", secret)
	m := newMock(t)
	s := sec(m.URL, "m")
	s.APIKeyEnv = "CTXOPT_CALL_KEY"
	if _, err := Decide(context.Background(), s, "x", []Question{{Name: "q", Instructions: "?"}}); err != nil {
		t.Fatal(err)
	}
	if got := m.auth.Load().(string); got != "Bearer "+secret {
		t.Errorf("decision auth header = %q", got)
	}
	if _, err := Complete(context.Background(), s, "x"); err != nil {
		t.Fatal(err)
	}
	if got := m.auth.Load().(string); got != "Bearer "+secret {
		t.Errorf("completion auth header = %q", got)
	}
	if v, ok := os.LookupEnv(privateKeyEnv); ok {
		t.Errorf("staged credential left in the environment: %q", v)
	}
}

func TestExecCredentialIsSentAndErrorsAreScrubbed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("posix helper script")
	}
	const secret = "sk-EXEC-SECRET-987654"
	helper := filepath.Join(t.TempDir(), "h.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf '"+secret+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A server that rejects and reflects the credential it was sent.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":"bad credential %s"}`, r.Header.Get("Authorization"))
	}))
	defer srv.Close()
	s := &model.Section{BaseURL: srv.URL + "/v1", Style: "openai", Model: "m",
		APIKeyExec: &model.ExecRef{Command: helper, Name: "WHATEVER"}}

	_, err1 := Decide(context.Background(), s, "x", []Question{{Name: "q", Instructions: "?"}})
	_, err2 := Complete(context.Background(), s, "x")
	for _, err := range []error{err1, err2} {
		if err == nil {
			t.Fatal("want a 401 failure")
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaked the secret: %v", err)
		}
		if !strings.Contains(err.Error(), "401") {
			t.Errorf("error should name the status: %v", err)
		}
	}
}

func TestUnreachableEndpointFailsCleanly(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // now nothing listens there
	s := sec(url, "m")
	s.TimeoutSeconds = 2
	if _, err := Decide(context.Background(), s, "x", []Question{{Name: "q", Instructions: "?"}}); err == nil {
		t.Error("decision against a dead endpoint must error")
	}
	if _, err := Complete(context.Background(), s, "x"); err == nil {
		t.Error("completion against a dead endpoint must error")
	}
}

func TestRetriesDefaultToNone(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	_, _ = Complete(context.Background(), sec(srv.URL, "m"), "x")
	if n.Load() != 1 {
		t.Fatalf("a failed paid call must not be silently retried: %d attempts", n.Load())
	}
}

// The library masks a "Bearer <key>" echo itself; a server that reflects the
// bare key in another shape is only caught by our own scrub. This test fails
// if scrubErr is removed from any of the three error paths.
func TestBareSecretEchoedByServerIsScrubbed(t *testing.T) {
	const secret = "sk-BARE-ECHO-SECRET-424242"
	t.Setenv("CTXOPT_ECHO_KEY", secret)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bare := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprintf(w, `{"error":"upstream rejected key=%s"}`, bare)
	}))
	defer srv.Close()
	s := &model.Section{BaseURL: srv.URL + "/v1", Style: "openai", Model: "m", APIKeyEnv: "CTXOPT_ECHO_KEY"}

	_, errDecide := Decide(context.Background(), s, "x", []Question{{Name: "q", Instructions: "?"}})
	_, errComplete := Complete(context.Background(), s, "x")
	for name, err := range map[string]error{"decide": errDecide, "complete": errComplete} {
		if err == nil {
			t.Fatalf("%s: want a failure", name)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the server echoed the key and it reached the error: %v", name, err)
		}
		if !strings.Contains(err.Error(), "upstream rejected") {
			t.Errorf("%s: the useful part of the error must survive scrubbing: %v", name, err)
		}
	}
}

func TestScrubErrReplacesTheValue(t *testing.T) {
	err := scrubErr(errors.New("failed with token sk-XYZ-1234567 in url"), "sk-XYZ-1234567")
	if strings.Contains(err.Error(), "sk-XYZ-1234567") {
		t.Fatalf("scrubErr left the value: %v", err)
	}
}
