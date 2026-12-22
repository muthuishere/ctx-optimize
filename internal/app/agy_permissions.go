package app

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The read-restriction check in front of the agy image lane. It does not
// interpret AGY's rule grammar: ANY deny or ask rule that is not clearly about
// something other than reading a file turns the lane off, as does anything that
// cannot be read or parsed. Not visible from a hook, and documented as a limit:
// rules an organisation pushes from the cloud, and rules added by a plugin.

// agySystemConfigs are the admin files named inside the agy binary.
var agySystemConfigs = []string{
	"/Library/Application Support/Antigravity/admin_settings.json",
	"/etc/antigravity/admin_settings.json",
}

// agyProcessArgs lists the command lines of running processes, one per line.
var agyProcessArgs = func() ([]byte, error) { return exec.Command("ps", "-axww", "-o", "args=").Output() }

// agyReadRestricted returns "" when no config scope restricts reading, else why
// the lane must stay off.
func agyReadRestricted(workspaces []string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "config-unreadable"
	}
	gem := filepath.Join(home, ".gemini")
	files := append([]string{filepath.Join(gem, "settings.json"), filepath.Join(gem, "antigravity-cli", "settings.json")}, agySystemConfigs...)
	dirs := []string{filepath.Join(gem, "config"), filepath.Join(gem, "config", "projects")}
	for _, w := range workspaces {
		for d := filepath.Clean(w); filepath.IsAbs(d); d = filepath.Dir(d) {
			for _, n := range []string{".agents", ".agent", "_agents", "_agent", ".gemini"} {
				dirs = append(dirs, filepath.Join(d, n))
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "config-unreadable"
		}
		for _, e := range ents {
			n := e.Name()
			if e.IsDir() || !strings.HasSuffix(n, ".json") || n == "hooks.json" || n == "mcp_config.json" {
				continue
			}
			files = append(files, filepath.Join(d, n))
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "config-unreadable"
		}
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		var v any
		if json.Unmarshal(b, &v) != nil {
			return "config-unparseable"
		}
		if agyHasReadRule(v) {
			return "read-rule"
		}
	}
	// `--settings` adds rules for one session only and reaches no file we can see.
	out, err := agyProcessArgs()
	if err != nil {
		return "process-list-unavailable"
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || filepath.Base(f[0]) != "agy" {
			continue
		}
		for _, a := range f[1:] {
			if strings.HasPrefix(a, "--settings") || strings.HasPrefix(a, "--gemini_dir") {
				return "session-settings"
			}
		}
	}
	return ""
}

// agyHasReadRule walks a parsed config for deny/ask lists.
func agyHasReadRule(v any) bool {
	switch t := v.(type) {
	case []any:
		for _, e := range t {
			if agyHasReadRule(e) {
				return true
			}
		}
	case map[string]any:
		for k, e := range t {
			lk := strings.ToLower(k)
			if lk == "toolpermission" && e == "strict" {
				return true
			}
			if strings.Contains(lk, "deny") || strings.HasPrefix(lk, "ask") {
				if agyRuleRestrictsReads(e) {
					return true
				}
				continue
			}
			if agyHasReadRule(e) {
				return true
			}
		}
	}
	return false
}

// agyRuleRestrictsReads: empty is no rule; a list is fine only when every entry
// is plainly about commands, MCP tools, writes or URLs; any other shape counts.
func agyRuleRestrictsReads(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case map[string]any:
		return len(t) > 0
	case []any:
		for _, e := range t {
			s, ok := e.(string)
			if !ok {
				return true
			}
			other := false
			for _, p := range []string{"command(", "mcp(", "write_file(", "read_url(", "unsandboxed("} {
				other = other || strings.HasPrefix(s, p)
			}
			if !other {
				return true
			}
		}
		return false
	}
	return true
}
