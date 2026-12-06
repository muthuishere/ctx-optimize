package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
)

// Codex is the Codex CLI, proven by the research PoC (0.170.0): a custom model_provider on the
// Responses wire, a dummy env_key, an isolated CODEX_HOME. Hooks need --dangerously-bypass-hook-trust
// (which adds two warning items to the --json stream; assertions must tolerate them).
type Codex struct{}

func (Codex) Name() string { return "codex" }

func (Codex) Detect(ctx context.Context) Capability {
	c := Capability{Name: "codex", Status: Verified, Wire: "openai-responses",
		BaseURL:  "[model_providers.mock] base_url + env_key (dummy) + CODEX_HOME; websocket probe answered 426 -> SSE",
		Headless: "codex exec --skip-git-repo-check --json --dangerously-bypass-approvals-and-sandbox --dangerously-bypass-hook-trust <prompt>",
		Reason:   "real binary ran against the fake model with a dummy key (research PoC; re-proven by ctx-e2e runs)"}
	detect(ctx, &c, "codex")
	return c
}

func (Codex) Prepare(e *Env, prompt string) (Launch, error) {
	if err := os.MkdirAll(e.CodexHome, 0o755); err != nil {
		return Launch{}, err
	}
	cfg := filepath.Join(e.CodexHome, "config.toml")
	existing, _ := os.ReadFile(cfg) // a setup hook may have written tables already: top-level keys must come first
	toml := fmt.Sprintf("model = \"mock-model\"\nmodel_provider = \"mock\"\ncheck_for_update_on_startup = false\n%s\n"+
		"[model_providers.mock]\nname = \"mock\"\nbase_url = \"%s/v1\"\nenv_key = \"MOCK_LLM_KEY\"\nwire_api = \"responses\"\nrequest_max_retries = 2\nstream_max_retries = 2\nstream_idle_timeout_ms = 5000\n",
		existing, e.ModelURL)
	if err := os.WriteFile(cfg, []byte(toml), 0o644); err != nil {
		return Launch{}, err
	}
	env := e.Base()
	env["MOCK_LLM_KEY"] = e2e.DummyKey
	return Launch{
		Argv: []string{"codex", "exec", "--skip-git-repo-check", "--json", "--dangerously-bypass-approvals-and-sandbox",
			"--dangerously-bypass-hook-trust", prompt},
		Env: env, Dir: e.Proj, ParseUsage: parseCodexUsage,
	}, nil
}

// Volatile: Codex prefixes every tool result with a random chunk id and a wall-clock time, and
// counts the output's tokens (which vary with the length of the run's temp path in the output).
func (Codex) Volatile() []*regexp.Regexp {
	return []*regexp.Regexp{regexp.MustCompile(`Chunk ID: [0-9a-f]+`), regexp.MustCompile(`Wall time: [0-9.]+ seconds`), regexp.MustCompile(`Original token count: [0-9]+`)}
}

func (Codex) RealConfigPaths(home string) []string {
	return []string{filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, ".codex", "hooks.json")}
}

func parseCodexUsage(out []byte) HostUsage {
	var u HostUsage
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var ev struct {
			Type  string `json:"type"`
			Usage struct {
				In  int `json:"input_tokens"`
				Out int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "turn.completed" {
			u = HostUsage{Found: true, In: ev.Usage.In, Out: ev.Usage.Out}
		}
	}
	return u
}
