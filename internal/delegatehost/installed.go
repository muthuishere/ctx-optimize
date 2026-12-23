package delegatehost

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Installed reports whether the host is really on this machine: its program is on
// PATH, or its config folder holds something only the host writes. A folder alone,
// or files ctx-optimize put there (install, delegate on), do not count.
func Installed(a HostAdapter) bool {
	switch h := a.(type) {
	case *ClaudeAdapter:
		if onPath("claude") || anyIn(h.ClaudeDir, ".claude.json", "projects", "sessions", "history.jsonl") {
			return true
		}
		home, err := os.UserHomeDir()
		return err == nil && h.isDefaultFolder() && anyIn(home, ".claude.json")
	case *DevinAdapter:
		return onPath("devin") || anyIn(h.DevinConfigDir, "cli") || hasForeignDevinConfig(h.configPath())
	case *OpenCodeAdapter:
		return h.binary() != "" || anyIn(h.ConfigDir, "opencode.json", "opencode.jsonc", "tui.json", "tui.jsonc", "cli.json", "service.json")
	case *CopilotAdapter:
		return onPath("copilot") || anyIn(h.Home, "config.json", "session-state", "session-store.db", "command-history-state.json", "logs")
	case *AgyAdapter:
		return onPath("agy") || anyIn(h.ConfigDir, "antigravity-cli")
	}
	return false
}

func onPath(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

func anyIn(dir string, names ...string) bool {
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return true
		}
	}
	return false
}

// hasForeignDevinConfig: config.json holds something ctx-optimize does not write.
func hasForeignDevinConfig(path string) bool {
	cfg, ok, err := readSettingsMap(path)
	if err != nil || !ok {
		return false
	}
	for k, v := range cfg {
		switch k {
		case "agent":
			agent, _ := v.(map[string]any)
			for ak := range agent {
				if ak != "subagent_model" && ak != "preferred_family_models" {
					return true
				}
			}
		case "hooks":
			events, _ := v.(map[string]any)
			for _, ev := range events {
				groups, _ := ev.([]any)
				for _, g := range groups {
					group, _ := g.(map[string]any)
					inner, _ := group["hooks"].([]any)
					for _, h := range inner {
						hm, _ := h.(map[string]any)
						if c, _ := hm["command"].(string); !strings.Contains(c, "ctx-optimize") {
							return true
						}
					}
				}
			}
		default:
			return true
		}
	}
	return false
}
