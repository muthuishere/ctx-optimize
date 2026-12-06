package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
)

// Claude is Claude Code, proven by the research PoC (2026-12-06, 2.1.337): ANTHROPIC_BASE_URL +
// a dummy ANTHROPIC_API_KEY + an isolated CLAUDE_CONFIG_DIR; Anthropic Messages SSE.
type Claude struct{}

func (Claude) Name() string { return "claude" }

func (Claude) Detect(ctx context.Context) Capability {
	c := Capability{Name: "claude", Wire: "anthropic-messages",
		BaseURL:  "ANTHROPIC_BASE_URL + dummy ANTHROPIC_API_KEY + CLAUDE_CONFIG_DIR",
		Headless: "claude -p <prompt> --output-format stream-json --verbose --permission-mode bypassPermissions",
		Reason:   "real binary ran against the fake model with a dummy key (research PoC; re-proven by ctx-e2e runs)"}
	detect(ctx, &c, "claude")
	deriveStatus(&c)
	return c
}

func (Claude) Prepare(e *Env, prompt string) (Launch, error) {
	env := e.Base()
	env["ANTHROPIC_BASE_URL"] = e.ModelURL
	env["ANTHROPIC_API_KEY"] = e2e.DummyKey
	env["DISABLE_AUTOUPDATER"] = "1"
	env["DISABLE_TELEMETRY"] = "1"
	env["DISABLE_ERROR_REPORTING"] = "1"
	env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = "1"
	return Launch{
		Argv: []string{"claude", "-p", prompt, "--output-format", "stream-json", "--verbose",
			"--permission-mode", "bypassPermissions", "--model", "claude-sonnet-5-5"},
		Env: env, Dir: e.Proj, ParseUsage: parseClaudeUsage,
	}, nil
}

func (Claude) RealConfigPaths(home string) []string {
	dirs := []string{filepath.Join(home, ".claude")}
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	// ~/.claude.json (and <config dir>/.claude.json) is rewritten by every live Claude session
	// (startup counters, caches), so only its security-relevant keys are watched (see KeyedPath)
	p := []string{KeyedPath(filepath.Join(home, ".claude.json"), ClaudeJSONKeys...)}
	for _, d := range dirs {
		p = append(p, filepath.Join(d, "settings.json"), filepath.Join(d, "settings.local.json"), filepath.Join(d, "hooks"),
			KeyedPath(filepath.Join(d, ".claude.json"), ClaudeJSONKeys...))
	}
	return p
}

// ClaudeJSONKeys are the .claude.json keys that change what a Claude session runs: hooks, MCP
// servers, env, permissions, and the same keys inside every "projects" entry.
var ClaudeJSONKeys = []string{"hooks", "mcpServers", "env", "permissions", "projects.*.mcpServers", "projects.*.hooks", "projects.*.allowedTools", "projects.*.enabledMcpjsonServers"}

func parseClaudeUsage(out []byte) HostUsage {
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
			Cost *float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "result" {
			u = HostUsage{Found: true, In: ev.Usage.In, Out: ev.Usage.Out, CostUSD: ev.Cost}
		}
	}
	return u
}
