package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
)

// Agy is the Antigravity CLI. Measured 2026-12-06 on 1.5.25: AGY_LLM_GATEWAY_URL +
// AGY_LLM_GATEWAY_API_KEY switch it to "auth_method=gateway", where it lists GET /v1beta/models and
// runs the agent loop over the Gemini wire (POST /v1beta/models/<m>:streamGenerateContent?alt=sse).
// It also dials its auto-updater over CONNECT, which the deny-all listener refuses. Launch flags
// follow Dynobox's antigravity harness (Apache-2.0; facts, not code).
type Agy struct{}

func (Agy) Name() string { return "agy" }

func (Agy) Detect(ctx context.Context) Capability {
	c := Capability{Name: "agy", Wire: "gemini-generate",
		BaseURL:  "AGY_LLM_GATEWAY_URL=<proxy> + AGY_LLM_GATEWAY_API_KEY (dummy); isolated HOME (~/.gemini)",
		Headless: "agy -p <prompt> --output-format stream-json --new-project --add-dir <proj> --dangerously-skip-permissions",
		Reason:   "real binary ran against the fake model with a dummy key over its LLM-gateway mode (ctx-e2e runs, 2026-12-06)"}
	detect(ctx, &c, "agy")
	deriveStatus(&c)
	return c
}

func (Agy) Prepare(e *Env, prompt string) (Launch, error) {
	env := e.Base()
	env["AGY_LLM_GATEWAY_URL"] = e.ModelURL
	env["AGY_LLM_GATEWAY_API_KEY"] = e2e.DummyKey
	env["AGY_CLI_DISABLE_AUTO_UPDATE"] = "true" // its updater dials a run.app host (measured under the egress guard; its log confirms the switch)
	return Launch{
		Argv: []string{"agy", "-p", prompt, "--output-format", "stream-json", "--print-timeout", "120s",
			"--new-project", "--add-dir", e.Proj, "--dangerously-skip-permissions"},
		Env: env, Dir: e.Proj, ParseUsage: parseAgyUsage,
	}, nil
}

// parseAgyUsage reads the final {"event":"result","result":{"usage":{"input_tokens","output_tokens"}}}.
func parseAgyUsage(out []byte) HostUsage {
	var u HostUsage
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var ev struct {
			Event  string `json:"event"`
			Result struct {
				Usage *struct {
					In  int `json:"input_tokens"`
					Out int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"result"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Event == "result" && ev.Result.Usage != nil {
			u = HostUsage{Found: true, In: ev.Result.Usage.In, Out: ev.Result.Usage.Out}
		}
	}
	return u
}

// Volatile: AGY previews a long tool output with its middle cut out, and the cut point moves by a
// few bytes between runs (measured: 10144 vs 10146 normalised bytes), so the marker, its counts and
// the partial lines on both sides of it are normalised. Its command output comes through a PTY that
// now and then writes "\r\r\n" for one line (measured 5 of 6 runs, at a random line), so carriage
// returns are normalised too.
func (Agy) Volatile() []*regexp.Regexp {
	return []*regexp.Regexp{regexp.MustCompile(`[0-9\r]*\n?<truncated [0-9]+ of [0-9]+ bytes from the middle of the output>\n[0-9\r]*`), regexp.MustCompile(`\r+`)}
}

func (Agy) RealConfigPaths(home string) []string {
	return []string{filepath.Join(home, ".gemini", "config", "hooks.json"), filepath.Join(home, ".gemini", "config", "mcp_config.json"),
		filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")}
}
