package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/store"
)

// AGY (Google Antigravity CLI) hooks, EXPERIMENTAL (ADR 2026-12-07-agy-host).
// AGY reads ~/.gemini/config/hooks.json, whose top-level keys are OWNER names
// (klark and herdr already live there). We own exactly one key, "ctx-optimize",
// and touch nothing else. PostToolUse is a GROUPED event (matcher + hooks); a flat
// entry under it never fires (measured on 1.5.25, not re-run since). PostToolUse is
// always registered; PreToolUse only when the image switch is on (read_file) or the
// large-read gate was switched on (read_file and run_command). 1.6.2 treats a
// PreToolUse reply with no decision as neutral; 1.5.25 treated it as a block.
const (
	AgyHostFlag        = " --host agy"
	AgyPostToolCommand = PostToolCommand + AgyHostFlag
	AgyOwnerKey        = "ctx-optimize"
	// AgyPostMatcher is a regex on AGY's tool name (the lower-cased step type).
	// read_file is the file tool on 1.6.2; view_file/grep_search/... are the 1.5.25 names.
	AgyPostMatcher = "run_command|read_file|view_file|grep_search|find_by_name|list_dir|read_url_content"
	// The image lane (config input-compress agy-image on, off by default): a PreToolUse
	// entry on the file tool only.
	AgyPreMatcher     = "read_file"
	AgyShuntMatcher   = "read_file|run_command" // once the large-read gate was switched on
	AgyPreToolCommand = "ctx-optimize hook pre-tool --host agy"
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
	// a bare ~/.gemini belongs to the Gemini CLI: agy keeps its own folder in it
	st, err := os.Stat(filepath.Join(home, ".gemini", "antigravity-cli"))
	return err == nil && st.IsDir()
}

// agyImageWanted reports the machine setting compress.agy_image = on. The
// PreToolUse entry exists only then: an entry nobody switched on would still run
// on every file read.
func agyImageWanted() bool {
	root, err := store.Root("")
	if err != nil {
		return false
	}
	g, err := store.LoadGlobalConfig(root)
	return err == nil && g.Compress != nil && g.Compress.AgyImage == "on"
}

// SyncAgyImageHook rewrites an existing owner entry so it matches the current
// agy-image setting; with no entry installed it does nothing.
func SyncAgyImageHook() (string, bool, error) {
	p, err := AgyHooksPath()
	if err != nil {
		return "", false, err
	}
	m, _, err := agyReadHooks(p)
	if err != nil {
		return p, false, err
	}
	if have, ok := m[AgyOwnerKey]; !ok || !agyEntryIsOurs(have) {
		return p, false, nil
	}
	return InstallAgyCompress()
}

func agyOwnerDoc(shunt bool) map[string]any {
	doc := map[string]any{
		"PostToolUse": []any{map[string]any{
			"matcher": AgyPostMatcher,
			"hooks": []any{map[string]any{
				"type": "command", "command": AgyPostToolCommand, "timeout": 30,
			}},
		}},
	}
	matcher := ""
	if agyImageWanted() {
		matcher = AgyPreMatcher
	}
	if shunt {
		matcher = AgyShuntMatcher
	}
	if matcher != "" {
		doc["PreToolUse"] = []any{map[string]any{
			"matcher": matcher,
			"hooks": []any{map[string]any{
				"type": "command", "command": AgyPreToolCommand, "timeout": 30,
			}},
		}}
	}
	return doc
}

// agyOriginalPath keeps the user's hooks.json as it was before our first entry,
// so uninstall can put the exact bytes back. It is not *.json, so AGY never reads it.
func agyOriginalPath(p string) string { return p + ".ctx-optimize-before" }

// agySaveOriginal records the file before the first install. No file = no copy.
func agySaveOriginal(p string) error {
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		_ = os.Remove(agyOriginalPath(p))
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(agyOriginalPath(p), b, 0o600)
}

// agyRestoreOriginal writes the saved bytes back when what would remain (rest) is
// still what the user had; a file they changed since is left to the caller.
func agyRestoreOriginal(p string, rest map[string]json.RawMessage) (bool, error) {
	b, err := os.ReadFile(agyOriginalPath(p))
	if err != nil {
		return false, nil
	}
	defer os.Remove(agyOriginalPath(p))
	was := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(b)) > 0 && json.Unmarshal(b, &was) != nil {
		return false, nil
	}
	delete(was, AgyOwnerKey)
	a, errA := json.Marshal(was)
	c, errC := json.Marshal(rest)
	if errA != nil || errC != nil || !jsonEqual(a, c) {
		return false, nil
	}
	fi, err := os.Stat(p)
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(p, b, fi.Mode().Perm())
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
	if m == nil { // "null" parses, into nothing
		return nil, true, fmt.Errorf("%s is not a JSON object; leaving it alone", p)
	}
	return m, true, nil
}

// ErrAgyForeignKey: hooks.json has a "ctx-optimize" entry we did not write.
var ErrAgyForeignKey = errors.New(`hooks.json already has a "ctx-optimize" entry that is not ours; leaving it alone`)

// agyEntryIsOurs: the owner entry runs at least one command and every command in
// it is a ctx-optimize hook.
func agyEntryIsOurs(raw json.RawMessage) bool {
	var events map[string]any
	if json.Unmarshal(raw, &events) != nil {
		return false
	}
	n := 0
	for _, v := range events {
		groups, ok := v.([]any)
		if !ok {
			continue // a setting such as "enabled"
		}
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			hs, _ := gm["hooks"].([]any)
			if c, ok := gm["command"].(string); ok {
				hs = append(hs, map[string]any{"command": c})
			}
			for _, h := range hs {
				hm, _ := h.(map[string]any)
				c, _ := hm["command"].(string)
				if !strings.HasPrefix(c, "ctx-optimize hook ") {
					return false
				}
				n++
			}
		}
	}
	return n > 0
}

// InstallAgyCompress adds the "ctx-optimize" owner entry to hooks.json, keeping
// every other owner as it is. A second run changes nothing.
func InstallAgyCompress() (string, bool, error) { return installAgy(false) }

// InstallAgyShunt also adds the large-read gate's PreToolUse matcher. It stays
// until uninstall; the switch is read by the hook on every call.
func InstallAgyShunt() (string, bool, error) { return installAgy(true) }

func installAgy(shunt bool) (string, bool, error) {
	p, err := AgyHooksPath()
	if err != nil {
		return "", false, err
	}
	m, _, err := agyReadHooks(p)
	if err != nil {
		return p, false, err
	}
	shunt = shunt || bytes.Contains(m[AgyOwnerKey], []byte(AgyShuntMatcher))
	want, err := json.Marshal(agyOwnerDoc(shunt))
	if err != nil {
		return p, false, err
	}
	have, ok := m[AgyOwnerKey]
	if ok && !agyEntryIsOurs(have) {
		return p, false, ErrAgyForeignKey
	}
	if ok && jsonEqual(have, want) {
		return p, false, nil
	}
	if !ok {
		if err := agySaveOriginal(p); err != nil {
			return p, false, err
		}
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
	if have, ok := m[AgyOwnerKey]; !ok || !agyEntryIsOurs(have) {
		return p, false, nil
	}
	delete(m, AgyOwnerKey)
	if restored, err := agyRestoreOriginal(p, m); restored || err != nil {
		return p, restored, err
	}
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
