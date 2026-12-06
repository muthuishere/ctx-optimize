package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
)

// Grok is xAI's Grok Build CLI (native binary, ~/.grok). Measured 2026-12-06 on 1.0.104: it reads
// GROK_XAI_API_BASE_URL + XAI_API_KEY (NOT the community grok-cli's GROK_BASE_URL/GROK_API_KEY that
// OrcaReplay's adapter sets), checks GET /v1/models and GET /v1/api-key, titles the session over
// the Responses wire (one tool: session_title) and runs the agent loop over Chat Completions SSE.
type Grok struct{}

func (Grok) Name() string { return "grok" }

func (Grok) Detect(ctx context.Context) Capability {
	c := Capability{Name: "grok", Wire: "openai-chat (+ openai-responses for the title)",
		BaseURL:  "GROK_XAI_API_BASE_URL=<proxy>/v1 + GROK_MODELS_BASE_URL + XAI_API_KEY (dummy); isolated HOME (~/.grok)",
		Headless: "grok -p <prompt> --output-format stream-json --always-approve --no-memory --disable-web-search",
		Reason:   "real binary ran against the fake model with a dummy key (ctx-e2e runs, 2026-12-06)"}
	detect(ctx, &c, "grok")
	deriveStatus(&c)
	return c
}

func (Grok) Prepare(e *Env, prompt string) (Launch, error) {
	env := e.Base()
	env["XAI_API_KEY"] = e2e.DummyKey
	env["GROK_XAI_API_BASE_URL"] = e.ModelURL + "/v1"
	env["GROK_MODELS_BASE_URL"] = e.ModelURL + "/v1"
	return Launch{
		Argv: []string{"grok", "-p", prompt, "--output-format", "stream-json", "--always-approve", "--no-memory", "--disable-web-search"},
		Env:  env, Dir: e.Proj, ParseUsage: parseGrokUsage,
	}, nil
}

// parseGrokUsage reads the final {"type":"result","usage":{"inputTokens","outputTokens"}} event.
func parseGrokUsage(out []byte) HostUsage {
	var u HostUsage
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var ev struct {
			Type  string `json:"type"`
			Usage *struct {
				In  int `json:"inputTokens"`
				Out int `json:"outputTokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "result" && ev.Usage != nil {
			u = HostUsage{Found: true, In: ev.Usage.In, Out: ev.Usage.Out}
		}
	}
	return u
}

func (Grok) RealConfigPaths(home string) []string {
	return []string{filepath.Join(home, ".grok", "config.toml"), filepath.Join(home, ".grok", "auth.json"), filepath.Join(home, ".grok", "hooks")}
}
