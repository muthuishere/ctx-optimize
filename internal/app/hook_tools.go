package app

import (
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
)

// The catch-all PostToolUse hook (ADR 54): the trigger is the SIZE of the
// result, not the tool. Bash and exec keep their own paths (hook.go); every
// other tool lands here. Each host/tool has a verified result shape and a
// verified replacement shape (spike 2026-11-27); a tool whose shape is not
// known passes through unchanged and is logged as "unknown-shape".

// devinPartialNote is carried by every preview built from Devin's overflow
// file: the spike measured 8.36 of 10.0 MB in one case, cause unknown, and the
// hook cannot tell.
const devinPartialNote = "Saved by Devin, may be partial."

// mcpPointerRE finds the saved file in Claude's pointer for an MCP result over
// about 25k tokens ("Error: result (N chars) exceeds maximum ... saved to <path>").
var mcpPointerRE = regexp.MustCompile("exceeds maximum[\\s\\S]*?saved to (/[^\\s\"'`]+?\\.(?:txt|json))")

// maxMCPPointer bounds what can be Claude's pointer string (about 1.6 KB).
const maxMCPPointer = 4096

// statsTool is the tool name as recorded in session stats: a fixed set of
// host tools by name, MCP tools as one bucket, anything else as "other".
func statsTool(name string) string {
	switch name {
	case "Read", "Grep", "Glob", "WebFetch", "read", "grep", "glob", "webfetch":
		return name
	}
	if strings.HasPrefix(name, "mcp__") {
		return "mcp"
	}
	return "other"
}

// toolTarget is one result under consideration: the text to size, what the
// host showed, and how to build the replacement object for a given preview.
type toolTarget struct {
	text    string
	shown   int
	spilled bool
	note    string
	hostOut bool                 // a replacement must be smaller than what the host showed (Devin views)
	field   string               // hookSpecificOutput field carrying the replacement
	build   func(out string) any // the replacement in the tool's own shape
}

// hookPostToolOther answers every PostToolUse that is not Bash/exec.
func hookPostToolOther(args []string, stdout io.Writer, session, tool string, input map[string]any, rawResp json.RawMessage, resp map[string]any, transcript string) {
	host := "claude"
	if _, ok := resp["success"].(bool); ok {
		if _, ok := resp["output"].(string); ok {
			host = "devin"
		}
	}
	rec := newHookRec(args, host, session, statsTool(tool), "")
	defer rec.flush()
	var tgt *toolTarget
	switch {
	case host == "devin":
		tgt = devinTarget(rec, resp)
	case strings.HasPrefix(tool, "mcp__"):
		tgt = claudeMCPTarget(rec, rawResp, transcript, session)
	default:
		tgt = claudeBuiltinTarget(rec, tool, resp)
	}
	if tgt == nil {
		return // the reason is already on rec
	}
	root := rec.root
	if root == "" {
		rec.ev.Reason = "no-store"
		return
	}
	if touchesArtifacts(root, input) {
		rec.artifactRead(root, input, tgt.shown)
		return
	}
	rec.setIn(tgt.text, tgt.shown, tgt.spilled)
	opts, keep := compressOptions(parseFlags(args), root)
	in := compress.Input{Text: tgt.text, Note: tgt.note}
	d := compress.Decide(root, in, opts, keep)
	if d.Changed && tgt.hostOut && len(d.Out) >= tgt.shown {
		d.Changed, d.Reason = false, "no-saving"
	}
	rec.setOut(d, d.Out)
	if !d.Changed {
		return
	}
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PostToolUse", tgt.field: tgt.build(d.Out)}})
}

// touchesArtifacts: a call whose input names one of our artifacts (a Read or
// Grep of the saved file) is a deliberate recovery and never compressed again.
func touchesArtifacts(root string, input map[string]any) bool {
	needle := compress.Dir(root) + string(filepath.Separator)
	for _, v := range input {
		if s, ok := v.(string); ok && strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// devinTarget: Devin's {success, output, error} for any tool but exec. The
// output is a view; a large one names overflow_path, the raw copy (partial
// sometimes, so the preview says so).
func devinTarget(rec *hookRec, resp map[string]any) *toolTarget {
	output, _ := resp["output"].(string)
	if ok, _ := resp["success"].(bool); !ok || resp["error"] != nil {
		rec.ev.Reason = "tool-failed"
		return nil
	}
	t := &toolTarget{text: output, shown: len(output), hostOut: true, field: "updatedToolOutput"}
	if op, _ := resp["overflow_path"].(string); op != "" {
		if !strings.Contains(output, op) {
			rec.ev.Reason = "unrecognized-shape"
			return nil
		}
		full, ok := devinOverflowFull(op)
		if !ok {
			rec.ev.Reason = "overflow-unreadable"
			return nil
		}
		t.text, t.spilled, t.note = full, true, devinPartialNote
	}
	t.build = func(out string) any {
		repl := map[string]any{}
		for k, v := range resp {
			repl[k] = v
		}
		delete(repl, "overflow_path")
		repl["output"] = out
		return repl
	}
	return t
}

// claudeMCPTarget: tool_response is a STRING (or the content-block array of
// the same text). Over about 25k tokens Claude already swapped it for a small
// pointer to a saved file, so the size comes from that file.
func claudeMCPTarget(rec *hookRec, raw json.RawMessage, transcript, session string) *toolTarget {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &blocks) != nil || len(blocks) == 0 {
			rec.ev.Reason = "unknown-shape"
			return nil
		}
		for _, b := range blocks {
			if b.Type != "text" {
				rec.ev.Reason = "not-text"
				return nil
			}
			text += b.Text
		}
	}
	t := &toolTarget{text: text, shown: len(text), field: "updatedMCPToolOutput"}
	// The pointer is about 1.6 KB; a big result that merely CONTAINS such a sentence
	// (a doc, a log, a hostile server) is content, not a pointer. And the file must
	// sit in THIS session's tool-results folder, not another session's.
	if len(text) > maxMCPPointer {
		// content: sized as is
	} else if m := mcpPointerRE.FindStringSubmatch(text); m != nil {
		if session == "" || !strings.Contains(filepath.ToSlash(m[1]), "/"+session+"/tool-results/") {
			rec.ev.Reason = "persisted-unreadable"
			return nil
		}
		full, ok := hostSavedFile(m[1], 0, transcript)
		if !ok {
			rec.ev.Reason = "persisted-unreadable"
			return nil
		}
		t.text, t.spilled = full, true
	}
	t.build = func(out string) any { return []any{map[string]any{"type": "text", "text": out}} }
	return t
}

// claudeBuiltinTarget: Read, Grep, Glob, WebFetch each have an object shape
// that must be mirrored (a plain string is ignored for Grep). Anything else is
// not known to be safe to rewrite.
func claudeBuiltinTarget(rec *hookRec, tool string, resp map[string]any) *toolTarget {
	if resp == nil {
		rec.ev.Reason = "unknown-shape"
		return nil
	}
	t := &toolTarget{field: "updatedToolOutput"}
	clone := func() map[string]any {
		c := map[string]any{}
		for k, v := range resp {
			c[k] = v
		}
		return c
	}
	switch tool {
	case "Read":
		f, _ := resp["file"].(map[string]any)
		content, ok := f["content"].(string)
		if !ok || (resp["type"] != nil && resp["type"] != "text") {
			rec.ev.Reason = "not-text"
			return nil
		}
		t.text = content
		t.build = func(out string) any {
			c, nf := clone(), map[string]any{}
			for k, v := range f {
				nf[k] = v
			}
			nf["content"] = out
			c["file"] = nf
			return c
		}
	case "Grep", "Glob":
		if content, ok := resp["content"].(string); ok && content != "" {
			t.text = content
			t.build = func(out string) any { c := clone(); c["content"] = out; return c }
			break
		}
		names, ok := resp["filenames"].([]any)
		if !ok {
			rec.ev.Reason = "unknown-shape"
			return nil
		}
		parts := make([]string, 0, len(names))
		for _, n := range names {
			s, ok := n.(string)
			if !ok {
				rec.ev.Reason = "unknown-shape"
				return nil
			}
			parts = append(parts, s)
		}
		t.text = strings.Join(parts, "\n")
		// the WHOLE filenames array is replaced (one element would leave the rest)
		t.build = func(out string) any { c := clone(); c["filenames"] = []any{out}; return c }
	case "WebFetch":
		s, ok := resp["result"].(string)
		if !ok {
			rec.ev.Reason = "unknown-shape"
			return nil
		}
		t.text = s
		t.build = func(out string) any { c := clone(); c["result"] = out; return c }
	default:
		rec.ev.Reason = "unknown-shape"
		return nil
	}
	t.shown = len(t.text)
	return t
}
