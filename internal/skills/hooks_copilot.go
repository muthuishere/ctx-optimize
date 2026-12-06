package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// GitHub Copilot CLI hook files (ADR 2026-12-06-copilot-host). Copilot reads
// every *.json in its user-level hooks directory ($COPILOT_HOME/hooks, default
// ~/.copilot/hooks; verified to fire in -p runs on 1.0.117, unlike
// repository-level files which need folder trust). We own two files there:
//
//	ctx-optimize.json           the sessionStart pointer (always, with the hooks)
//	ctx-optimize-compress.json  postToolUse compress + preToolUse image shrink (opt-in)
//
// The compress file is separate so switching compression on or off never
// rewrites the pointer file.
const (
	CopilotHostFlag        = " --host copilot"
	CopilotPostToolCommand = PostToolCommand + CopilotHostFlag
	CopilotPreToolCommand  = PreToolCommand + CopilotHostFlag

	// CopilotPostMatcher is a regex anchored by Copilot as ^(?:...)$ against
	// toolName: the built-ins whose output is data (see copilotAllowed).
	CopilotPostMatcher = "bash|powershell|view|grep|rg|glob|web_fetch"

	// CopilotPreToolPowerShell must reach "exit 0" whatever the command does: a
	// missing binary (CommandNotFoundException), a thrown error or a non-zero exit
	// of the native command all end at the exit, and $ErrorActionPreference is
	// forced to a value that cannot turn a native error into a terminating one
	// before it. (Copilot denies the tool call on any preToolUse failure.)
	CopilotPreToolPowerShell = "$ErrorActionPreference = 'SilentlyContinue'; try { " + CopilotPreToolCommand + " } catch { } finally { exit 0 }"

	copilotCompressFile = "ctx-optimize-compress.json"
	copilotSessionFile  = "ctx-optimize.json"
)

// CopilotHome is Copilot's configuration directory: $COPILOT_HOME, else ~/.copilot.
func CopilotHome() (string, error) {
	if d := os.Getenv("COPILOT_HOME"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".copilot"), nil
}

// CopilotHooksDir is the user-level hooks directory.
func CopilotHooksDir() (string, error) {
	h, err := CopilotHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "hooks"), nil
}

// CopilotFound reports whether Copilot CLI is on this machine: the binary on
// PATH or its configuration directory present.
func CopilotFound() bool {
	if OnPath("copilot") {
		return true
	}
	h, err := CopilotHome()
	if err != nil {
		return false
	}
	st, err := os.Stat(h)
	return err == nil && st.IsDir()
}

// copilotCompressDoc is the compress hook file. The preToolUse entry is
// FAIL-CLOSED on Copilot's side (a missing binary, a crash or any non-zero
// exit denies the tool call), so its commands always exit 0: a hook that
// cannot run leaves the call untouched. postToolUse is fail-open natively.
func copilotCompressDoc() map[string]any {
	return map[string]any{
		"version": 1,
		"hooks": map[string]any{
			"postToolUse": []any{map[string]any{
				"type": "command", "matcher": CopilotPostMatcher,
				"bash": CopilotPostToolCommand, "powershell": CopilotPostToolCommand,
				"timeoutSec": 30,
			}},
			"preToolUse": []any{map[string]any{
				"type": "command", "matcher": "view",
				"bash":       CopilotPreToolCommand + " || true",
				"powershell": CopilotPreToolPowerShell,
				"timeoutSec": 15,
			}},
		},
	}
}

// InstallCopilotCompress writes the compress + image-shrink hook file. It never
// overwrites a file of that name that is not ours.
func InstallCopilotCompress() (string, bool, error) {
	dir, err := CopilotHooksDir()
	if err != nil {
		return "", false, err
	}
	p := filepath.Join(dir, copilotCompressFile)
	out, err := marshalSettings(copilotCompressDoc())
	if err != nil {
		return p, false, err
	}
	if old, err := os.ReadFile(p); err == nil {
		if string(old) == string(out) {
			return p, false, nil
		}
		if !copilotFileIsOurs(old) {
			return p, false, fmt.Errorf("%s exists and is not ctx-optimize's; leaving it alone", p)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return p, false, err
	}
	return p, true, writeSettings(p, out)
}

// copilotSessionDoc is the sessionStart pointer file: Copilot's
// userPromptSubmitted cannot inject context, so the pointer rides sessionStart
// (fires once per session) with Copilot's own {additionalContext} contract.
func copilotSessionDoc() map[string]any {
	return map[string]any{
		"version": 1,
		"hooks": map[string]any{
			"sessionStart": []any{map[string]any{
				"type": "command",
				"bash": hookCommand + " --format copilot",
			}},
		},
	}
}

// copilotOurCommands is every command line a ctx-optimize version has written into these two files.
// A hook entry is ours only when each of its command keys holds exactly one of them: a command that
// chains something of the user's ("ctx-optimize hook post-tool; my-linter") is not in the set.
func copilotOurCommands() map[string]bool {
	return map[string]bool{
		CopilotPostToolCommand:             true,
		CopilotPreToolCommand + " || true": true,
		CopilotPreToolCommand + "; exit 0": true, // earlier PowerShell wrapper
		CopilotPreToolPowerShell:           true,
		hookCommand + " --format copilot":  true,
	}
}

// copilotEntryKeysAreOurs: besides the command lines, an entry of ours carries only the keys we write,
// with the values we write. An env, cwd, a changed timeoutSec, a different matcher or any key we do not
// write is the user's own customisation of an entry, so the file is theirs.
func copilotEntryKeysAreOurs(e map[string]any) bool {
	for k, v := range e {
		switch k {
		case "bash", "powershell", "command": // checked against copilotOurCommands by the caller
		case "type":
			if v != "command" {
				return false
			}
		case "matcher":
			if v != CopilotPostMatcher && v != "view" {
				return false
			}
		case "timeoutSec":
			if n, ok := v.(float64); !ok || (n != 30 && n != 15) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// copilotFileIsOurs is the ownership test for the two files above: the content is exactly what we
// write now, or it is a hooks document in which EVERY entry carries at least one of bash/powershell/
// command and every one of those is exactly one of our command lines. A file that merely mentions
// ctx-optimize, chains a command of the user's after ours, or holds an entry with no command at all
// is not ours and is never overwritten or deleted.
func copilotFileIsOurs(b []byte) bool {
	for _, want := range []map[string]any{copilotCompressDoc(), copilotSessionDoc()} {
		if out, err := marshalSettings(want); err == nil && string(out) == string(b) {
			return true
		}
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil {
		return false
	}
	for k := range top {
		if k != "version" && k != "hooks" {
			return false // a key of the user's at the top level
		}
	}
	var doc struct {
		Hooks map[string][]map[string]any `json:"hooks"`
	}
	if json.Unmarshal(b, &doc) != nil || len(doc.Hooks) == 0 {
		return false
	}
	ours := copilotOurCommands()
	for _, entries := range doc.Hooks {
		if len(entries) == 0 {
			return false
		}
		for _, e := range entries {
			if !copilotEntryKeysAreOurs(e) {
				return false
			}
			n := 0
			for _, k := range []string{"bash", "powershell", "command"} {
				v, present := e[k]
				if !present {
					continue
				}
				s, _ := v.(string)
				if !ours[s] {
					return false
				}
				n++
			}
			if n == 0 {
				return false
			}
		}
	}
	return true
}

// removeCopilotHookFiles deletes the files above that are ours.
func removeCopilotHookFiles() ([]string, error) {
	dir, err := CopilotHooksDir()
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, name := range []string{copilotSessionFile, copilotCompressFile} {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if !copilotFileIsOurs(b) {
			continue // not ours
		}
		if err := os.Remove(p); err != nil {
			return removed, err
		}
		removed = append(removed, p)
	}
	return removed, nil
}
