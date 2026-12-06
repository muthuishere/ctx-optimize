package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
				"powershell": CopilotPreToolCommand + "; exit 0",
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
		if !strings.Contains(string(old), PostToolCommand) && !strings.Contains(string(old), PreToolCommand) {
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
		var doc map[string]any
		if json.Unmarshal(b, &doc) != nil || !strings.Contains(string(b), "ctx-optimize") {
			continue // not ours
		}
		if err := os.Remove(p); err != nil {
			return removed, err
		}
		removed = append(removed, p)
	}
	return removed, nil
}
