package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Devin runs the hooks in ~/.claude/settings.json AND its own config.json
// (verified devin 3000.15.14, ADR 2026-11-28-devin-double-hook). Its own
// entries carry --host devin, so the Claude-settings copy can see, when Devin
// runs it, that Devin has its own and step aside.
const (
	DevinHostFlag        = " --host devin"
	DevinPostToolCommand = PostToolCommand + DevinHostFlag
	DevinPreToolCommand  = PreToolCommand + DevinHostFlag
)

// DevinHasOwnHook reports whether Devin's config.json holds exactly command
// under event. Unreadable or malformed config: false (the caller then runs).
func DevinHasOwnHook(event, command string) bool {
	p, err := DevinConfigPath()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	var root struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &root) != nil {
		return false
	}
	for _, g := range root.Hooks[event] {
		for _, h := range g.Hooks {
			if h.Command == command {
				return true
			}
		}
	}
	return false
}

// installEventHookExact is installEventHook for a command that extends an
// older one (base): an entry with exactly command is a no-op; any other entry
// of ours (base) under event is replaced, so an unflagged install migrates
// instead of doubling.
func installEventHookExact(p, event, matcher, base, command string, timeout int) (string, bool, error) {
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
	entries, _ := hooks[event].([]any)
	ours, exact := 0, 0
	for _, e := range entries {
		g, _ := e.(map[string]any)
		inner, _ := g["hooks"].([]any)
		for _, h := range inner {
			hm, _ := h.(map[string]any)
			c, _ := hm["command"].(string)
			if c == command {
				exact++
				ours++
			} else if b, _ := json.Marshal(h); strings.Contains(string(b), base) {
				ours++
			}
		}
	}
	if exact == 1 && ours == 1 {
		return p, false, nil
	}
	entry := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command, "timeout": timeout}}}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	hooks[event] = append(dropOurs(entries, base), entry)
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
