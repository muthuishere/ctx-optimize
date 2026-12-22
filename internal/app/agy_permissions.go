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
	// A running agy's own command line can add rules no file holds (`--settings`).
	out, err := agyProcessArgs()
	if err != nil {
		return "process-list-unavailable"
	}
	return agyCommandLines(string(out))
}

// agyHarmlessFlags are the only agy flags known not to change which files may be
// read. An allow-list: a flag not named here, known or new, turns the lane off.
var agyHarmlessFlags = map[string]bool{
	"p": true, "print": true, "prompt": true, "i": true, "prompt-interactive": true, "print-timeout": true,
	"output-format": true, "input-format": true, "log-file": true, "model": true, "effort": true,
	"c": true, "continue": true, "r": true, "resume": true, "conversation": true,
	"new-project": true, "project": true, "add-dir": true,
}

// agyCommandLines reads `ps -o args=` output, where the arguments are joined by
// spaces and quoting is lost. It returns "" only when every agy command line can
// be read with certainty and holds nothing but harmless flags. An agy path that
// may contain a space cannot be told from a program followed by arguments, so it
// counts as uncertain. A dash word inside a prompt counts as a flag.
func agyCommandLines(ps string) string {
	seen := false
	for _, line := range strings.Split(ps, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if filepath.Base(f[0]) != "agy" {
			if agyPathWithSpace(f) {
				return "session-uncertain"
			}
			continue
		}
		seen = true
		for _, a := range f[1:] {
			if !strings.HasPrefix(a, "-") {
				continue // a value or a positional
			}
			name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
			if !agyHarmlessFlags[name] {
				return "session-settings"
			}
		}
	}
	// agy started this hook, so a list without it cannot see it (another name, a
	// wrapper): its flags are unknown
	if !seen {
		return "session-uncertain"
	}
	return ""
}

// agyPathWithSpace: the line may start with a path to agy that holds spaces
// ("/Users/a b/bin/agy"): an absolute first word, then, before any flag, a word
// ending in "/agy".
func agyPathWithSpace(f []string) bool {
	if !strings.HasPrefix(f[0], "/") {
		return false
	}
	for _, w := range f[1:] {
		if strings.HasPrefix(w, "-") {
			return false
		}
		if strings.HasSuffix(w, "/agy") {
			return true
		}
	}
	return false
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
