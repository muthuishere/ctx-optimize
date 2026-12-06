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

// OpenCode is the OpenCode CLI, proven by the research PoC (2.3.0): a custom provider in an
// isolated XDG config and "run --standalone" (without it the CLI attaches to a shared background
// service, research G4).
type OpenCode struct{}

func (OpenCode) Name() string { return "opencode" }

func (OpenCode) Detect(ctx context.Context) Capability {
	c := Capability{Name: "opencode", Status: Verified, Wire: "anthropic-messages",
		BaseURL:  "providers.mock (package anthropic-compatible, settings.baseURL) in XDG_CONFIG_HOME/opencode/opencode.json + run --standalone",
		Headless: "opencode run --standalone --auto --format json -m mock/mock-model <prompt>",
		Reason:   "real binary ran against the fake model with a dummy key (research PoC; re-proven by ctx-e2e runs). main has no OpenCode compression adapter"}
	detect(ctx, &c, "opencode")
	return c
}

func (OpenCode) Prepare(e *Env, prompt string) (Launch, error) {
	dir := filepath.Join(e.XDGConfig, "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Launch{}, err
	}
	path := filepath.Join(dir, "opencode.json")
	cfg := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	provs, _ := cfg["providers"].(map[string]any)
	if provs == nil {
		provs = map[string]any{}
	}
	provs["mock"] = map[string]any{
		"package":  "@opencode/ai/providers/anthropic-compatible",
		"settings": map[string]any{"baseURL": e.ModelURL + "/v1", "apiKey": e2e.DummyKey},
		"models":   map[string]any{"mock-model": map[string]any{"name": "mock-model"}},
	}
	cfg["providers"], cfg["update"] = provs, "disable"
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return Launch{}, err
	}
	return Launch{
		Argv: []string{"opencode", "run", "--standalone", "--auto", "--format", "json", "-m", "mock/mock-model", prompt},
		Env:  e.Base(), Dir: e.Proj, ParseUsage: parseOpenCodeUsage,
	}, nil
}

// Volatile: OpenCode appends "full output saved to <data>/shell/<project hash>/sh_<random>.out";
// a background subagent's result names its session ("sessionID: ses_<random>").
func (OpenCode) Volatile() []*regexp.Regexp {
	return []*regexp.Regexp{regexp.MustCompile(`shell/[0-9a-f]+/sh_[0-9A-Za-z]+\.out`), regexp.MustCompile(`ses_[0-9A-Za-z]{8,}`)}
}

func (OpenCode) RealConfigPaths(home string) []string {
	return []string{filepath.Join(home, ".config", "opencode")}
}

func parseOpenCodeUsage(out []byte) HostUsage {
	var u HostUsage
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var cost float64
	for sc.Scan() {
		var ev struct {
			Type string `json:"type"`
			Part struct {
				Cost   float64 `json:"cost"`
				Tokens struct {
					In  int `json:"input"`
					Out int `json:"output"`
				} `json:"tokens"`
			} `json:"part"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "step_finish" {
			u.Found = true
			u.In += ev.Part.Tokens.In
			u.Out += ev.Part.Tokens.Out
			cost += ev.Part.Cost
		}
	}
	if u.Found {
		u.CostUSD = &cost
	}
	return u
}

var _ = fmt.Sprintf
