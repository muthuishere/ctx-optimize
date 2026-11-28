package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// installCatchAllPostTool registers the compression hook as ONE PostToolUse
// entry with matcher "*" (ADR 54: the trigger is size, not the tool). An older
// install scoped to Bash (Claude) or exec (Devin) is migrated: our hook leaves
// that group, anything else in the group stays, and a single "*" entry is
// added. Already exactly right: no write, changed=false.
func installCatchAllPostTool(p, command string) (string, bool, error) {
	settings := map[string]any{}
	if data, err := os.ReadFile(p); err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return p, false, fmt.Errorf("parse %s: %w (not touching it)", p, err)
		}
	} else if !os.IsNotExist(err) {
		return p, false, err
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	entries, _ := hooks["PostToolUse"].([]any)
	ours, catchAll := 0, 0
	for _, e := range entries {
		g, _ := e.(map[string]any)
		inner, _ := g["hooks"].([]any)
		for _, h := range inner {
			if b, _ := json.Marshal(h); strings.Contains(string(b), PostToolCommand) {
				ours++
				hm, _ := h.(map[string]any)
				if m, _ := g["matcher"].(string); m == "*" && len(inner) == 1 && hm["command"] == command {
					catchAll++
				}
			}
		}
	}
	if ours == 1 && catchAll == 1 {
		return p, false, nil
	}
	kept := dropOurs(entries, PostToolCommand)
	hooks["PostToolUse"] = append(kept, map[string]any{
		"matcher": "*",
		"hooks":   []any{map[string]any{"type": "command", "command": command, "timeout": 30}},
	})
	settings["hooks"] = hooks
	out, err := marshalSettings(settings)
	if err != nil {
		return p, false, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, false, err
	}
	return p, true, writeSettings(p, out)
}
