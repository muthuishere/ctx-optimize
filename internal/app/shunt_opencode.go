package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// The shunt gate on OpenCode (ADR 2026-12-22-host-parity). The decision is the shared hookShunt;
// only the payload shape, the worker lookup, the deny wording and the install differ. OpenCode's
// plugin hook is the transport: it asks before a `read` or `shell` call and fails the call with the
// deny reason. A subagent runs in a child session: the plugin never asks the binary about one, so OpenCode
// writes no "subagent" audit row (Claude and Devin do).

// openCodeShuntInput maps OpenCode's tool and input names onto the ones the gate reads. An unknown
// tool returns ok=false (the call runs).
func openCodeShuntInput(tool string, in map[string]any, cwd string) (string, map[string]any, string, bool) {
	switch tool {
	case "read":
		out := map[string]any{}
		for k, v := range in {
			out[k] = v
		}
		out["file_path"] = in["path"]
		return "Read", out, cwd, true
	case "shell":
		if wd, _ := in["workdir"].(string); wd != "" {
			if !filepath.IsAbs(wd) {
				wd = filepath.Join(cwd, wd)
			}
			cwd = wd
		}
		return "Bash", in, cwd, true
	}
	return "", nil, "", false
}

// openCodeWorkerAvailable: only the user-level ctx-scout counts; a repo's own agent file never does.
func openCodeWorkerAvailable() bool {
	dir, err := skills.OpenCodeConfigDir()
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "agents", shuntWorkerRole+".md"))
	return err == nil && st.Mode().IsRegular()
}

func openCodeShuntReason(size, how string, c shuntCand) string {
	return fmt.Sprintf("ctx-optimize shunt: %s is %s, too large to load whole into your context. "+
		"Delegate the read: call the subagent tool with agent %q, giving it this file path and your specific question; "+
		"it returns a short file:line brief and the file never enters your context. "+
		"For exact content to edit, read a range instead (%s: never gated). Reading this same file whole again in this session is allowed.",
		c.displayPath, size, shuntWorkerRole, how)
}

// ensureShuntHookOpenCode: the gate lives in the OpenCode plugin, so switching it on installs that
// plugin, under the same `hooks` consent as the other hosts.
func ensureShuntHookOpenCode(f *flags, storeRoot string, stdout io.Writer) error {
	if !skills.OpenCodeFound() {
		return nil
	}
	gcfg, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return err
	}
	choice := gcfg.Hooks
	if sc, err := resolveScope(f); err == nil && sc.cfg != nil && sc.cfg.Hooks != "" {
		choice = sc.cfg.Hooks
	}
	allowed, err := skills.HookPlatforms(choice)
	if err != nil {
		return err
	}
	if !allowed["opencode"] {
		fmt.Fprintf(stdout, "opencode shunt plugin skipped (config hooks = %s) — install it yourself: ctx-optimize install --opencode --compress\n", strings.ToUpper(orAll(choice)))
		return nil
	}
	path, changed, warn, err := skills.InstallOpenCodePluginChecked()
	if err != nil {
		return err
	}
	if warn != "" {
		fmt.Fprintln(stdout, "opencode "+warn)
	}
	if changed {
		fmt.Fprintf(stdout, "opencode shunt plugin installed: %s (restart OpenCode to load it)\n", path)
	}
	if !openCodeWorkerAvailable() {
		fmt.Fprintf(stdout, "warning: no %s OpenCode agent is installed, so the gate allows every OpenCode read until one exists — run: ctx-optimize delegate opencode on\n", shuntWorkerRole)
	}
	return nil
}
