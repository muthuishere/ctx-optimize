package proxy

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

type fixed struct{ rep *Reply }

func (f fixed) Serve(c *Call) (*Reply, error) { c.Note.Reply = "fixed"; return f.rep, nil }

func sseReply() *Reply {
	return SSE(wire.Anthropic, []string{"event: a\ndata: {}\n\n", "event: b\ndata: {}\n\n", "event: c\ndata: {}\n\n"})
}

func post(t *testing.T, base, path, key, body string) (*http.Response, string, error) {
	req, _ := http.NewRequest("POST", base+path, strings.NewReader(body))
	req.Header.Set("x-api-key", key)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp, string(b), err
}

const body = `{"model":"m","stream":true,"tools":[{"name":"Bash"},{"name":"Read"}],"messages":[{"role":"user","content":"x"}]}`

func TestFaultStatuses(t *testing.T) {
	faults, err := ParseFaults("429@1,503@2")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{Backend: fixed{sseReply()}, Faults: faults}))
	defer srv.Close()
	r1, _, _ := post(t, srv.URL, "/v1/messages", "k", body)
	r2, _, _ := post(t, srv.URL, "/v1/messages", "k", body)
	r3, b3, _ := post(t, srv.URL, "/v1/messages", "k", body)
	if r1.StatusCode != 429 || r1.Header.Get("Retry-After") != "0" || r2.StatusCode != 503 || r3.StatusCode != 200 || !strings.Contains(b3, "event: c") {
		t.Fatalf("%d %d %d %q", r1.StatusCode, r2.StatusCode, r3.StatusCode, b3)
	}
}

func TestTruncateBrokenAndStall(t *testing.T) {
	faults, _ := ParseFaults("truncate@1:20,broken@2,stall@3")
	p := New(Config{Backend: fixed{sseReply()}, Faults: faults})
	srv := httptest.NewServer(p)
	defer srv.Close()
	if _, got, err := post(t, srv.URL, "/v1/messages", "k", body); err == nil && len(got) > 20 {
		t.Fatalf("truncate delivered %d bytes without a transport error", len(got))
	}
	_, b2, _ := post(t, srv.URL, "/v1/messages", "k", body)
	if !strings.Contains(b2, "{broken") || strings.Contains(b2, "event: c\n") {
		t.Fatalf("broken stream: %q", b2)
	}
	start := time.Now()
	req, _ := http.NewRequest("POST", srv.URL+"/v1/messages", strings.NewReader(body))
	resp, err := (&http.Client{Timeout: 500 * time.Millisecond}).Do(req)
	if err == nil {
		_, err = io.ReadAll(resp.Body)
	}
	if err == nil || time.Since(start) < 400*time.Millisecond {
		t.Fatalf("stall must hold the client until it gives up (err=%v after %s)", err, time.Since(start))
	}
	time.Sleep(100 * time.Millisecond)
	var gaveUp bool
	for _, r := range p.Records() {
		if r.Fault == "stall@3" && r.ClientGaveUpMs > 0 {
			gaveUp = true
		}
	}
	if !gaveUp {
		t.Fatal("the stall record must say how long the client waited")
	}
}

func TestLogNeverHoldsHeaderValuesAndForeignCredentialIsAProblem(t *testing.T) {
	p := New(Config{Backend: fixed{sseReply()}})
	srv := httptest.NewServer(p)
	defer srv.Close()
	post(t, srv.URL, "/v1/messages", "fake-key-not-real", body)
	post(t, srv.URL, "/v1/messages", "sk-ant-REALLOOKINGSECRETVALUE1234", body)
	recs := p.Records()
	if !recs[0].CredDummy || recs[0].CredForeign || recs[1].CredDummy || !recs[1].CredForeign {
		t.Fatalf("%+v %+v", recs[0], recs[1])
	}
	for _, r := range recs {
		for _, v := range append(r.HeaderNames, r.ToolNames...) {
			if strings.Contains(v, "REALLOOKING") {
				t.Fatal("a credential value reached the log")
			}
		}
	}
	probs := p.Problems()
	if len(probs) != 1 || probs[0].Kind != "foreign-credential" || strings.Contains(probs[0].Detail, "REALLOOKING") {
		t.Fatalf("%+v", probs)
	}
}

func TestNonModelTrafficIsStubbedAndWebsocketGets426(t *testing.T) {
	srv := httptest.NewServer(New(Config{Backend: fixed{sseReply()}}))
	defer srv.Close()
	get := func(path string, h map[string]string) int {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if get("/v1/models", nil) != 200 || get("/v1/responses", map[string]string{"Upgrade": "websocket", "Connection": "Upgrade"}) != 426 || get("/api/other", nil) != 404 {
		t.Fatal("stub statuses")
	}
	if r, _, _ := post(t, srv.URL, "/v1/messages/count_tokens", "k", "{}"); r.StatusCode != 200 {
		t.Fatal("count_tokens")
	}
}

func TestReplayStrictness(t *testing.T) {
	norm := tape.NewNormalizer("/tmp/ctxe2e-x")
	tp := &tape.Tape{Exchanges: []tape.Exchange{
		{Key: "POST /v1/messages tools=true tool_results=0", Status: 200, Chunks: []tape.Chunk{{Data: "event: a\ndata: {\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}\n\n"}}},
		{Key: "POST /v1/messages tools=true tool_results=1", Status: 200, ToolResults: []string{"OUT ${ROOT}"}, Chunks: []tape.Chunk{{Data: "event: z\n\n"}}},
	}}
	rp := NewReplay(tp, true, norm)
	p := New(Config{Backend: rp, Norm: norm})
	srv := httptest.NewServer(p)
	defer srv.Close()
	r, _, _ := post(t, srv.URL, "/v1/messages", "k", body)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	with := func(result string) string {
		return `{"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":[{"type":"tool_result","content":"` + result + `"}]}]}`
	}
	if r, _, _ := post(t, srv.URL, "/v1/messages", "k", with("OUT DIFFERENT")); r.StatusCode != 400 {
		t.Fatalf("a changed tool result must be a 400 (x-should-retry:false) in strict replay: %d", r.StatusCode)
	}
	if r, _, _ := post(t, srv.URL, "/v1/messages", "k", with("OUT /tmp/ctxe2e-x")); r.StatusCode != 200 {
		t.Fatalf("a normalised-equal result must match: %d", r.StatusCode)
	}
	if r, _, _ := post(t, srv.URL, "/v1/messages", "k", body); r.StatusCode != 400 {
		t.Fatalf("a request past the recorded count must be a 400 (x-should-retry:false): %d", r.StatusCode)
	}
	kinds := map[string]int{}
	for _, pr := range p.Problems() {
		kinds[pr.Kind]++
	}
	if kinds["mismatch"] != 1 || kinds["miss"] != 1 || len(rp.Unconsumed()) != 0 {
		t.Fatalf("%v unconsumed=%v", kinds, rp.Unconsumed())
	}
}

func TestRecorderStoresNoRequestDataAndScrubs(t *testing.T) {
	leaky := SSE(wire.Anthropic, []string{"event: a\ndata: sk-ant-api03-ABCDEFGHIJKLMNOPQRSTUV\n\n"})
	rec := &Recorder{Next: fixed{leaky}, Norm: tape.NewNormalizer()}
	srv := httptest.NewServer(New(Config{Backend: rec}))
	defer srv.Close()
	post(t, srv.URL, "/v1/messages", "fake-key-not-real", body)
	tp := rec.Tape(tape.Header{})
	if len(tp.Exchanges) != 1 || strings.Contains(tp.Exchanges[0].Chunks[0].Data, "sk-ant") {
		t.Fatalf("%+v", tp.Exchanges)
	}
	for k := range tp.Exchanges[0].Header {
		ok := false
		for _, a := range tape.KeepHeaders {
			ok = ok || a == k
		}
		if !ok {
			t.Fatalf("header %s is not on the allowlist", k)
		}
	}
}

func TestUpstreamIsLoopbackOnly(t *testing.T) {
	for _, bad := range []string{"https://api.anthropic.com", "http://api.anthropic.com", "http://10.0.0.5:80", "https://127.0.0.1:9", "ftp://x", "nonsense"} {
		if _, err := NewHTTPUpstream(bad); err == nil {
			t.Errorf("%q accepted: recording from a non-loopback upstream must be refused", bad)
		}
	}
	for _, ok := range []string{"http://127.0.0.1:8080", "http://localhost:1", "http://[::1]:7"} {
		if _, err := NewHTTPUpstream(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
}

func TestDenyRefusesConnectAndInventories(t *testing.T) {
	d, err := StartDeny()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c, err := net.Dial("tcp", strings.TrimPrefix(d.URL(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "CONNECT api.example.com:443 HTTP/1.1\r\nHost: api.example.com:443\r\n\r\n")
	buf := make([]byte, 64)
	n, _ := c.Read(buf)
	if !strings.Contains(string(buf[:n]), "403") {
		t.Fatalf("CONNECT was not refused: %q", buf[:n])
	}
	if got := d.Denied(); len(got) != 1 || got[0] != "api.example.com:443" {
		t.Fatalf("%v", got)
	}
}

func TestParseFaultsErrors(t *testing.T) {
	for _, bad := range []string{"429", "429@0", "nope@1", "truncate@1", "truncate@1:x", "429@x"} {
		if _, err := ParseFaults(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if fs, err := ParseFaults(" 429@1 , truncate@2:300 ,"); err != nil || len(fs) != 2 || fs[1].Arg != 300 {
		t.Fatalf("%v %v", fs, err)
	}
}
