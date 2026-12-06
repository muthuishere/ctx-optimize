package host

import (
	"context"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
)

// Copilot is GitHub Copilot CLI, proven by the research PoC (1.0.117): BYOK provider variables with
// COPILOT_OFFLINE=true (no GitHub sign-in), Anthropic Messages SSE. Its JSON output carries no
// token usage (only premiumRequests), so host usage is never "found".
type Copilot struct{}

func (Copilot) Name() string { return "copilot" }

func (Copilot) Detect(ctx context.Context) Capability {
	c := Capability{Name: "copilot", Wire: "anthropic-messages",
		BaseURL:  "COPILOT_OFFLINE=true + COPILOT_PROVIDER_TYPE=anthropic + COPILOT_PROVIDER_BASE_URL + dummy COPILOT_PROVIDER_API_KEY + COPILOT_HOME",
		Headless: "copilot -p <prompt> --allow-all-tools --output-format json --no-auto-update",
		Reason:   "real binary ran against the fake model with a dummy key (research PoC; re-proven by ctx-e2e runs). Project-level hooks did not fire in -p mode (research G5); user-level hooks do"}
	detect(ctx, &c, "copilot")
	deriveStatus(&c)
	return c
}

func (Copilot) Prepare(e *Env, prompt string) (Launch, error) {
	if err := os.MkdirAll(filepath.Join(e.CopilotHome, "hooks"), 0o755); err != nil {
		return Launch{}, err
	}
	env := e.Base()
	env["COPILOT_OFFLINE"] = "true"
	env["COPILOT_AUTO_UPDATE"] = "false"
	env["COPILOT_PROVIDER_TYPE"] = "anthropic"
	env["COPILOT_PROVIDER_BASE_URL"] = e.ModelURL
	env["COPILOT_PROVIDER_API_KEY"] = e2e.DummyKey
	env["COPILOT_MODEL"] = "claude-sonnet-mock"
	return Launch{
		Argv: []string{"copilot", "-p", prompt, "--allow-all-tools", "--output-format", "json", "--no-auto-update"},
		Env:  env, Dir: e.Proj,
	}, nil
}

func (Copilot) RealConfigPaths(home string) []string {
	dirs := []string{filepath.Join(home, ".copilot")}
	if d := os.Getenv("COPILOT_HOME"); d != "" {
		dirs = append(dirs, d)
	}
	var p []string
	for _, d := range dirs {
		p = append(p, filepath.Join(d, "hooks"), filepath.Join(d, "config.json"), filepath.Join(d, "mcp-config.json"))
	}
	return p
}
