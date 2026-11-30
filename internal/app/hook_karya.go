package app

import (
	"encoding/json"
	"io"
	"slices"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// Karya host adapter (ADR 2026-11-30-karya-host). Karya's command hooks are
// Claude-shaped; verified on karya dev dfef7ad+: PostToolUse stdin is
// {tool_name, tool_input, tool_use_id, tool_response:{output, isError},
// duration_ms, session_id, cwd, ...} for EVERY tool (bash, read, glob, MCP
// alike), and a reply carrying hookSpecificOutput.updatedToolOutput (a string)
// replaces the result's text. A failing call is a different event
// (PostToolUseFailure) which we never register, so an error result always
// reaches the model whole. No logic lives here: the decision is the same
// compress.Decide every other host uses.

// hostFlag is the --host value of a hook entry ("" for Claude's own).
func hostFlag(args []string) string { return parseFlags(args).strs["host"] }

// karyaStatsTool labels a Karya tool in the stats rows: its shell tool by
// name, the rest as every other host's tools.
func karyaStatsTool(name string) string {
	if name == "bash" {
		return name
	}
	return statsTool(name)
}

// karyaClipMarker starts the line Karya puts where it dropped the middle of a
// result above ~50 KB, before any hook ran.
const karyaClipMarker = "…[output clipped:"

const karyaClipNote = "Karya clipped this result itself before saving; this copy is Karya's, not the full output."

// karyaReplaceCap is the capability a Karya build lists in a PostToolUse
// payload when it honours updatedToolOutput. A build without it ignores the
// reply, so compressing would record a saving the model never got.
const karyaReplaceCap = "updatedToolOutput"

func hookPostToolKarya(args []string, stdout io.Writer, session, tool string, input map[string]any, rawResp json.RawMessage, cwd string, caps []string) {
	command, _ := input["command"].(string)
	rec := newHookRec(args, "karya", session, karyaStatsTool(tool), command)
	defer rec.flush()
	if !hookSwitchOn(args, switches.InputCompression, cwd) {
		rec.ev.Reason = "disabled" // switched off: the result stays as Karya made it
		return
	}
	var resp struct {
		Output  *string `json:"output"`
		IsError bool    `json:"isError"`
	}
	if json.Unmarshal(rawResp, &resp) != nil || resp.Output == nil {
		rec.ev.Reason = "unknown-shape"
		return
	}
	if resp.IsError {
		rec.ev.Reason = "tool-failed"
		return
	}
	if !slices.Contains(caps, karyaReplaceCap) {
		rec.ev.Reason = "no-replace-support" // this Karya cannot replace a result: nothing is saved, nothing is claimed
		return
	}
	if tool == "REPL" {
		rec.ev.Reason = "unknown-shape" // Code Mode's own result object ({code, result, stdout, ...}); its calls are hooked one by one
		return
	}
	root := rec.root
	if root == "" {
		rec.ev.Reason = "no-store"
		return
	}
	if touchesArtifacts(root, input) {
		rec.ev.Reason = "artifact-read"
		return
	}
	text := *resp.Output
	rec.setIn(text, len(text), false)
	opts, keep := compressOptions(parseFlags(args), root)
	in := compress.Input{Text: text}
	if strings.Contains(text, karyaClipMarker) {
		in.Note = karyaClipNote
	}
	if tool == "bash" {
		zero := 0 // PostToolUse fires only for a call that succeeded
		in.Command, in.ExitCode = command, &zero
	}
	d := compress.Decide(root, in, opts, keep)
	rec.setOut(d, d.Out)
	if !d.Changed {
		return
	}
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PostToolUse", "updatedToolOutput": d.Out}})
}
