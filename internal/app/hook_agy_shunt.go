package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// The shunt gate on agy, EXPERIMENTAL (ADR 2026-12-07-agy-host): the shared gate's
// thresholds, targeted-read rule, deny-once memory and audit reasons, answering
// AGY's PreToolUse with {"decision":"deny","reason":…}. A worker's own call is
// never blocked (its conversationId differs from rootConversationId). On any
// doubt it prints nothing, which leaves the call to AGY's own rules.
func hookShuntAgy(args []string, p *agyPrePayload, stdout io.Writer) {
	root, err := store.Root(parseFlags(args).strs["store"])
	if err != nil {
		return
	}
	cfg := shuntSettings(root)
	if cfg.mode != "route" {
		return
	}
	var cands []shuntCand
	tool := "Read"
	switch p.ToolCall.Name {
	case "read_file":
		for _, k := range []string{"StartLine", "EndLine", "ByteOffset"} {
			if v, ok := p.ToolCall.Args[k]; ok && v != nil {
				return // a ranged read is targeted
			}
		}
		path, _ := p.ToolCall.Args["Path"].(string)
		if c, ok := shuntFile(path, p.Cwd, cfg); ok {
			cands = []shuntCand{c}
		}
	case "run_command":
		tool = "Bash"
		cmd, _ := p.ToolCall.Args["CommandLine"].(string)
		cands = shuntBashCands(map[string]any{"command": cmd}, p.Cwd, cfg)
	}
	if len(cands) == 0 {
		return
	}
	big := cands[0]
	var paths []string
	for _, c := range cands {
		if c.size > big.size {
			big = c
		}
		if !insideStoreRoot(root, c.path) {
			paths = append(paths, c.path)
		}
	}
	if insideStoreRoot(root, big.path) {
		return
	}
	reason := ""
	switch {
	case p.Root != "" && p.Conv != p.Root:
		reason = "subagent"
	case hookOrigin == originScript:
		reason = "script-internal" // never deny a call a program may have made
	case !agyWorkerAvailable():
		reason = "no-worker"
	case p.Root == "":
		reason = "no-session"
	default:
		switch shuntClaim(root, p.Root, paths) {
		case shuntFirst:
			reason = "denied"
		case shuntRepeat:
			reason = "allowed-repeat"
		default:
			reason = "no-state"
		}
	}
	if auditOn(root) {
		_, keep := compressOptions(parseFlags(args), root)
		compressstats.Record(root, keep, compressstats.Event{Kind: "shunt", Origin: string(hookOrigin), Host: agyHostName,
			Session: compressstats.SessionID(p.Root), Tool: tool, Reason: reason,
			Lines: big.lines, BytesIn: int(big.size), TokensBefore: int(big.size) / 4})
	}
	if reason != "denied" {
		return
	}
	writeHookJSON(stdout, map[string]any{"decision": "deny", "reason": agyShuntReason(big)})
}

func agyShuntReason(c shuntCand) string {
	size := strconv.Itoa(c.lines) + " lines"
	if c.byBytes {
		size = strconv.Itoa(int((c.size+1023)/1024)) + " KB"
	}
	return "ctx-optimize shunt: " + c.displayPath + " is " + size + ", too large to load whole into your context. " +
		"Delegate the read: call invoke_subagent with TypeName \"" + shuntWorkerRole + "\", this file path and your specific question; it answers with a short file:line brief and the file never enters your context. " +
		"For exact content, read a range instead (read_file with StartLine and EndLine: never gated). Reading this same file whole again in this session is allowed."
}

// agyWorkerAvailable: the ctx-scout agent file is where `delegate agy on` writes it.
func agyWorkerAvailable() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(home, ".gemini", "config", "agents", shuntWorkerRole+".md"))
	return err == nil && st.Mode().IsRegular()
}

// ensureShuntHookAgy adds run_command to the agy PreToolUse entry when the gate
// is switched on, under the same "hooks" key and host detection as compression.
func ensureShuntHookAgy(storeRoot string, stdout io.Writer) error {
	g, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return err
	}
	allowed, err := skills.HookPlatforms(g.Hooks)
	if err != nil {
		return err
	}
	if !allowed["agy"] || !skills.AgyFound() {
		return nil // silent, like the other newer adapters
	}
	path, _ := skills.AgyHooksPath()
	before := audit.FileHash(path)
	p, changed, err := skills.InstallAgyShunt()
	if errors.Is(err, skills.ErrAgyForeignKey) {
		_, err = fmt.Fprintf(stdout, "agy      no gate: %v\n", err)
		return err
	}
	if err != nil {
		return err
	}
	if changed {
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.hooks shunt agy", Target: p,
			BeforeHash: before, AfterHash: audit.FileHash(p)})
	}
	note := "agy      shunt gate (PreToolUse, read_file|run_command): " + p
	if !agyWorkerAvailable() {
		note += " — no ctx-scout agent yet, so it allows every read; run: ctx-optimize delegate agy on"
	}
	_, err = io.WriteString(stdout, note+"\n")
	return err
}
