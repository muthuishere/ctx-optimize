package skills

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// AGY (Google Antigravity CLI) hooks, EXPERIMENTAL (ADR 2026-12-07-agy-host).
// AGY reads ~/.gemini/config/hooks.json, whose top-level keys are OWNER names
// (klark and herdr already live there). We own exactly one key, "ctx-optimize",
// and touch nothing else. PostToolUse is a GROUPED event (matcher + hooks); a flat
// entry under it never fires (measured on 1.5.25). We register no PreToolUse: AGY
// treats a PreToolUse reply that carries no decision as a block, and no image lane
// is proven, so there is nothing for that hook to do.
const (
	AgyHostFlag        = " --host agy"
	AgyPostToolCommand = PostToolCommand + AgyHostFlag
	AgyOwnerKey        = "ctx-optimize"
	// AgyPostMatcher is a regex on AGY's tool name (the lower-cased step type).
	AgyPostMatcher = "run_command|view_file|grep_search|find_by_name|list_dir|read_url_content"
)

// AgyHooksPath is AGY's global hooks file: ~/.gemini/config/hooks.json.
func AgyHooksPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "config", "hooks.json"), nil
}

// AgyFound reports whether AGY is on PATH or has a ~/.gemini directory.
func AgyFound() bool {
	if OnPath("agy") {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(home, ".gemini"))
	return err == nil && st.IsDir()
}

func agyOwnerDoc() map[string]any {
	return map[string]any{
		"PostToolUse": []any{map[string]any{
			"matcher": AgyPostMatcher,
			"hooks": []any{map[string]any{
				"type": "command", "command": AgyPostToolCommand, "timeout": 30,
			}},
		}},
	}
}

func agyReadHooks(p string) (map[string]json.RawMessage, bool, error) {
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return map[string]json.RawMessage{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	m := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(b)) == 0 {
		return m, true, nil
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, true, fmt.Errorf("%s is not a JSON object (%v); leaving it alone", p, err)
	}
	return m, true, nil
}

// InstallAgyCompress adds the "ctx-optimize" owner entry to hooks.json, keeping
// every other owner as it is. A second run changes nothing.
func InstallAgyCompress() (string, bool, error) {
	p, err := AgyHooksPath()
	if err != nil {
		return "", false, err
	}
	m, _, err := agyReadHooks(p)
	if err != nil {
		return p, false, err
	}
	want, err := json.Marshal(agyOwnerDoc())
	if err != nil {
		return p, false, err
	}
	if have, ok := m[AgyOwnerKey]; ok && jsonEqual(have, want) {
		return p, false, nil
	}
	m[AgyOwnerKey] = want
	out, err := marshalSettings(m)
	if err != nil {
		return p, false, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, false, err
	}
	return p, true, writeSettings(p, out)
}

// RemoveAgyHooks deletes only the "ctx-optimize" owner entry; the file is removed
// when that leaves it empty. Returns the path when something was removed.
func RemoveAgyHooks() (string, bool, error) {
	p, err := AgyHooksPath()
	if err != nil {
		return "", false, err
	}
	m, exists, err := agyReadHooks(p)
	if err != nil || !exists {
		return p, false, err
	}
	if _, ok := m[AgyOwnerKey]; !ok {
		return p, false, nil
	}
	delete(m, AgyOwnerKey)
	if len(m) == 0 {
		return p, true, os.Remove(p)
	}
	out, err := marshalSettings(m)
	if err != nil {
		return p, false, err
	}
	return p, true, writeSettings(p, out)
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return bytes.Equal(xa, ya)
}
