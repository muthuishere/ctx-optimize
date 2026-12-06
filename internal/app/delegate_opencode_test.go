package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDelegateOpenCodeEndToEndOnTheCLI(t *testing.T) {
	home := hostEnv(t)
	t.Setenv("CTX_OPTIMIZE_STATE_DIR", filepath.Join(home, "state"))
	cfg := filepath.Join(home, ".config", "opencode")
	os.MkdirAll(cfg, 0o755)
	if out, _ := runCLI(t, 0, "delegate", "hosts"); !strings.Contains(out, "opencode") || !strings.Contains(out, "installed=true") {
		t.Fatalf("hosts must list opencode as installed:\n%s", out)
	}
	out, _ := runCLI(t, 0, "delegate", "opencode", "on", "--subagent-model", "acme/small", "--dry-run")
	if !strings.Contains(out, "DRY-RUN") || !strings.Contains(out, "model=acme/small") {
		t.Fatalf("dry run:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(cfg, "agents")); err == nil {
		t.Fatal("dry run wrote agents")
	}
	out, _ = runCLI(t, 0, "delegate", "opencode", "on", "--subagent-model", "acme/small")
	if !strings.Contains(out, "APPLIED") || !strings.Contains(out, "restart_required=true") || strings.Contains(out, ".claude") {
		t.Fatalf("on:\n%s", out)
	}
	b, err := os.ReadFile(filepath.Join(cfg, "agents", "ctx-builder.md"))
	if err != nil || !strings.Contains(string(b), "model: acme/small") {
		t.Fatalf("agent file: %v\n%s", err, b)
	}
	if out, _ := runCLI(t, 0, "delegate", "opencode", "status"); !strings.Contains(out, "acme/small") || !strings.Contains(out, "ctx-scout") {
		t.Fatalf("status:\n%s", out)
	}
	runCLI(t, 0, "delegate", "opencode", "off")
	if ents, _ := os.ReadDir(filepath.Join(cfg, "agents")); len(ents) != 0 {
		t.Fatalf("off must remove every managed agent: %v", ents)
	}
}
