package run

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
)

// The fake host is this test binary re-executed: it speaks the Anthropic Messages or the OpenAI
// Responses wire like a coding agent (tools offered, run the shell call, send the result back,
// print a result line with usage), so the whole runner, proxy, tape, faults, tripwire and
// assertions are exercised with no real CLI installed.

func TestMain(m *testing.M) {
	if os.Getenv("E2E_FAKE_HOST") != "" {
		os.Exit(fakeHostMain())
	}
	os.Exit(m.Run())
}

func fakeHostMain() int {
	base := os.Getenv("E2E_BASE_URL")
	wireKind := os.Getenv("E2E_FAKE_HOST")
	key := os.Getenv("E2E_FAKE_KEY")
	if os.Getenv("E2E_DUMP_ENV") != "" {
		var names []string
		for _, kv := range os.Environ() {
			names = append(names, strings.SplitN(kv, "=", 2)[0])
		}
		sort.Strings(names)
		fmt.Println("ENV:" + strings.Join(names, ","))
		fmt.Println("HOME:" + os.Getenv("HOME"))
		for _, kv := range os.Environ() { // a caller secret under any name
			if strings.Contains(kv, "should-not-leak") {
				fmt.Println("LEAKED:" + kv)
			}
		}
	}
	// egress probes (the reviewer's list): a proxied CONNECT, a request that ignores the proxy, a
	// raw TCP dial to a loopback listener that is not the harness's, a DNS lookup
	for _, probe := range strings.Split(os.Getenv("E2E_EGRESS"), ",") {
		switch {
		case probe == "connect":
			u, _ := url.Parse("https://example.invalid")
			tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
			_, err := (&http.Client{Transport: tr, Timeout: 3 * time.Second}).Get(u.String())
			fmt.Println("EGRESS-CONNECT-ERR:", err != nil)
		case probe == "noproxy": // TEST-NET-1: never a real host, so no real request even unguarded
			tr := &http.Transport{Proxy: nil}
			_, err := (&http.Client{Transport: tr, Timeout: 2 * time.Second}).Get("http://192.0.2.1/")
			fmt.Println("EGRESS-NOPROXY-ERR:", err != nil)
		case strings.HasPrefix(probe, "dial="):
			c, err := net.DialTimeout("tcp", strings.TrimPrefix(probe, "dial="), 2*time.Second)
			if err == nil {
				c.Close()
			}
			fmt.Println("EGRESS-DIAL-ERR:", err != nil)
		case probe == "dns":
			_, err := net.LookupHost("example.invalid")
			fmt.Println("EGRESS-DNS-ERR:", err != nil)
		// the same three through Apple platform binaries, whose sandbox denials macOS reports
		case probe == "exec-noproxy":
			err := exec.Command("/usr/bin/curl", "-s", "-m", "2", "--noproxy", "*", "http://192.0.2.1/").Run()
			fmt.Println("EGRESS-EXEC-NOPROXY-ERR:", err != nil)
		case strings.HasPrefix(probe, "exec-dial="):
			h, p, _ := net.SplitHostPort(strings.TrimPrefix(probe, "exec-dial="))
			err := exec.Command("/usr/bin/nc", "-z", "-w", "1", h, p).Run()
			fmt.Println("EGRESS-EXEC-DIAL-ERR:", err != nil)
		case probe == "exec-dns":
			err := exec.Command("/usr/bin/curl", "-s", "-m", "2", "--noproxy", "*", "http://example.invalid/").Run()
			fmt.Println("EGRESS-EXEC-DNS-ERR:", err != nil)
		}
	}
	prompt := os.Getenv("E2E_PROMPT")
	salt := os.Getenv("E2E_SALT")
	client := &http.Client{}
	post := func(path string, body any) (string, int, error) {
		b, _ := json.Marshal(body)
		for try := 0; ; try++ {
			req, _ := http.NewRequest("POST", base+path, bytes.NewReader(b))
			req.Header.Set("content-type", "application/json")
			req.Header.Set("x-api-key", key)
			resp, err := client.Do(req)
			if err == nil {
				out, rerr := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode == 200 && rerr == nil && !strings.Contains(string(out), "{broken") {
					return string(out), 200, nil
				}
				if resp.StatusCode != 200 && resp.StatusCode != 429 && resp.StatusCode != 500 && resp.StatusCode != 503 && resp.StatusCode != 529 {
					return string(out), resp.StatusCode, nil
				}
			}
			if try >= 3 {
				return "", 0, fmt.Errorf("gave up after retries: %v", err)
			}
		}
	}
	readTool := map[string]any{"name": "Read", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}
	shellTool := map[string]any{"name": "Bash", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}}}}
	var inTok, outTok int
	var toolResults []string
	var calls []string // assistant tool_use blocks (anthropic) / call ids
	for turn := 0; turn < 6; turn++ {
		var out string
		var err error
		if wireKind == "responses" {
			in := []any{map[string]any{"type": "message", "role": "user", "content": prompt}}
			for i, tr := range toolResults {
				in = append(in, map[string]any{"type": "function_call_output", "call_id": calls[i], "output": tr})
			}
			fn := map[string]any{"type": "function", "name": "exec_command", "parameters": map[string]any{"type": "object", "properties": map[string]any{"cmd": map[string]any{"type": "string"}}}}
			rd := map[string]any{"type": "function", "name": "read_file", "parameters": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}
			out, _, err = post("/v1/responses", map[string]any{"model": "m", "stream": true, "input": in, "tools": []any{fn, rd}})
		} else {
			msgs := []any{map[string]any{"role": "user", "content": prompt + os.Getenv("E2E_HOOK_TEXT")}}
			for i, tr := range toolResults {
				msgs = append(msgs, map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": calls[i], "name": "Bash", "input": map[string]any{}}}},
					map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": calls[i], "content": tr}}})
			}
			out, _, err = post("/v1/messages", map[string]any{"model": "m", "stream": true, "max_tokens": 10, "messages": msgs, "tools": []any{shellTool, readTool}})
		}
		if err != nil {
			fmt.Println("HOST-ERROR:", err)
			return 3
		}
		id, name, args, text := "", "", "", ""
		sc := bufio.NewScanner(strings.NewReader(out))
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		var partial strings.Builder
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev map[string]any
			if json.Unmarshal([]byte(line[6:]), &ev) != nil {
				continue
			}
			switch ev["type"] {
			case "message_start":
				u := ev["message"].(map[string]any)["usage"].(map[string]any)
				inTok += int(u["input_tokens"].(float64))
			case "message_delta":
				outTok += int(ev["usage"].(map[string]any)["output_tokens"].(float64))
			case "content_block_start":
				cb := ev["content_block"].(map[string]any)
				if cb["type"] == "tool_use" {
					id, name = cb["id"].(string), cb["name"].(string)
				}
			case "content_block_delta":
				d := ev["delta"].(map[string]any)
				if p, ok := d["partial_json"].(string); ok {
					partial.WriteString(p)
				}
				if t, ok := d["text"].(string); ok {
					text += t
				}
			case "response.output_item.done":
				it := ev["item"].(map[string]any)
				if it["type"] == "function_call" {
					id, name, args = it["call_id"].(string), it["name"].(string), it["arguments"].(string)
				} else if c, ok := it["content"].([]any); ok && len(c) > 0 {
					text += c[0].(map[string]any)["text"].(string)
				}
			case "response.completed":
				u := ev["response"].(map[string]any)["usage"].(map[string]any)
				inTok += int(u["input_tokens"].(float64))
				outTok += int(u["output_tokens"].(float64))
			}
		}
		if args == "" {
			args = partial.String()
		}
		if name == "" {
			fmt.Println("FINAL:", text)
			break
		}
		var in map[string]any
		_ = json.Unmarshal([]byte(args), &in)
		cmdline, _ := in["command"].(string)
		if cmdline == "" {
			cmdline, _ = in["cmd"].(string)
		}
		res, _ := exec.Command("sh", "-c", cmdline+"; echo "+salt).CombinedOutput()
		toolResults = append(toolResults, string(res))
		calls = append(calls, id)
	}
	b, _ := json.Marshal(map[string]any{"type": "result", "usage": map[string]any{"input_tokens": inTok, "output_tokens": outTok}, "total_cost_usd": 0.0001})
	fmt.Println(string(b))
	return 0
}

type fakeAdapter struct {
	wire      string
	key       string
	salt      string
	hookText  string
	dumpEnv   bool
	egress    string
	notSupp   bool
	notInstal bool
}

func (a fakeAdapter) Name() string { return "claude" } // borrows a known name so scenarios validate

func (a fakeAdapter) Detect(context.Context) host.Capability {
	return host.Capability{Name: "claude", Installed: !a.notInstal, Version: "fake-1", Status: host.Verified, Wire: a.wire}
}

func (a fakeAdapter) Prepare(e *host.Env, prompt string) (host.Launch, error) {
	if a.notSupp {
		return host.Launch{}, host.ErrNotSupported
	}
	exe, _ := os.Executable()
	env := e.Base()
	env["E2E_FAKE_HOST"] = a.wire
	env["E2E_BASE_URL"] = e.ModelURL
	k := a.key
	if k == "" {
		k = e2e.DummyKey
	}
	env["E2E_FAKE_KEY"] = k
	env["E2E_PROMPT"] = prompt
	env["E2E_SALT"] = a.salt
	env["E2E_HOOK_TEXT"] = a.hookText
	if a.dumpEnv {
		env["E2E_DUMP_ENV"] = "1"
	}
	if a.egress != "" {
		env["E2E_EGRESS"] = a.egress
	}
	return host.Launch{Argv: []string{exe}, Env: env, Dir: e.Proj, ParseUsage: func(out []byte) host.HostUsage {
		sc := bufio.NewScanner(bytes.NewReader(out))
		var u host.HostUsage
		for sc.Scan() {
			var ev struct {
				Type  string                `json:"type"`
				Usage struct{ In, Out int } `json:"usage"`
			}
			var raw map[string]any
			if json.Unmarshal(sc.Bytes(), &raw) == nil && raw["type"] == "result" {
				ev.Usage.In = int(raw["usage"].(map[string]any)["input_tokens"].(float64))
				ev.Usage.Out = int(raw["usage"].(map[string]any)["output_tokens"].(float64))
				u = host.HostUsage{Found: true, In: ev.Usage.In, Out: ev.Usage.Out}
			}
		}
		return u
	}}, nil
}

func (a fakeAdapter) RealConfigPaths(string) []string { return nil }

var _ = net.IPv4len
