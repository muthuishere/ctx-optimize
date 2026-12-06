package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// GitHub Copilot CLI host adapter (ADR 2026-12-06-copilot-host). Copilot's
// command hooks speak camelCase JSON on stdin; verified on Copilot CLI 1.0.117:
//
//	postToolUse  {sessionId, timestamp, cwd, toolCallId, toolName, toolArgs{...},
//	              toolResult{resultType:"success", textResultForLlm}}
//	preToolUse   {sessionId, timestamp, cwd, toolCallId, toolName, toolArgs{...}}
//
// A reply of {"modifiedResult":{"resultType":"success","textResultForLlm":...}}
// replaces what the model sees; {"modifiedArgs":{...}} replaces a call's input.
// A bash command that exits non-zero is still resultType "success": its exit
// code is only in the trailer line "<shellId: N completed with exit code C>".
// A failed tool is a different event (postToolUseFailure), which we never
// register, so an error always reaches the model whole. No logic lives here:
// the decision is the same compress.Decide every other host uses.

const copilotHostName = "copilot"

// copilotShellTrailer is the line Copilot appends to a finished shell result.
var copilotShellTrailer = regexp.MustCompile(`<shellId: [^ >]+ completed with exit code (-?\d+)>\s*$`)

// copilotAllowed is the allowlist of Copilot tools whose results we replace:
// the built-ins whose output is data. Everything else (edit, create, task,
// ask_user, MCP tools whose toolName shape is not verified, ...) carries an
// instruction or a report the model must read whole, and passes through.
func copilotAllowed(tool string) bool {
	switch tool {
	case "bash", "powershell", "view", "grep", "rg", "glob", "web_fetch":
		return true
	}
	return false
}

func copilotShell(tool string) bool { return tool == "bash" || tool == "powershell" }

// copilotStatsTool labels a Copilot tool in the stats rows with the buckets the
// other hosts use (read, grep, glob, webfetch), its shell tool by name.
func copilotStatsTool(tool string) string {
	switch tool {
	case "bash", "powershell":
		return tool
	case "view":
		return "read"
	case "grep", "rg":
		return "grep"
	case "glob":
		return "glob"
	case "web_fetch":
		return "webfetch"
	}
	return "other"
}

// copilotPayload is the camelCase subset every Copilot tool hook shares.
type copilotPayload struct {
	SessionID  string         `json:"sessionId"`
	Cwd        string         `json:"cwd"`
	ToolName   string         `json:"toolName"`
	ToolArgs   map[string]any `json:"toolArgs"`
	ToolResult *struct {
		ResultType string  `json:"resultType"`
		Text       *string `json:"textResultForLlm"`
	} `json:"toolResult"`
}

func readCopilotPayload(stdin io.Reader) (copilotPayload, bool) {
	var p copilotPayload
	raw, err := io.ReadAll(stdin)
	if err != nil || json.Unmarshal(raw, &p) != nil || p.ToolName == "" {
		return p, false
	}
	return p, true
}

// hookPostToolCopilot answers Copilot's postToolUse.
func hookPostToolCopilot(args []string, stdout io.Writer, stdin io.Reader) {
	p, ok := readCopilotPayload(stdin)
	if !ok {
		return
	}
	hookCwd = p.Cwd
	defer func() { hookCwd = "" }()
	command, _ := p.ToolArgs["command"].(string)
	rec := newHookRec(args, copilotHostName, p.SessionID, copilotStatsTool(p.ToolName), command)
	defer rec.flush()
	if !hookSwitchOn(args, switches.InputCompression, p.Cwd) {
		rec.ev.Reason = "disabled" // switched off: the result stays as Copilot made it
		return
	}
	if p.ToolResult == nil || p.ToolResult.Text == nil {
		rec.ev.Reason = "unknown-shape"
		return
	}
	if p.ToolResult.ResultType != "success" {
		rec.ev.Reason = "tool-failed"
		return
	}
	if !copilotAllowed(p.ToolName) {
		rec.ev.Reason = "tool-not-allowed"
		return
	}
	root := rec.root
	if root == "" {
		rec.ev.Reason = "no-store"
		return
	}
	if touchesArtifacts(root, p.ToolArgs) {
		rec.ev.Reason = "artifact-read"
		return
	}
	text := *p.ToolResult.Text
	in := compress.Input{Text: text}
	if copilotShell(p.ToolName) {
		m := copilotShellTrailer.FindStringSubmatch(text)
		if m == nil {
			rec.ev.Reason = "not-final" // a background or still-running command: a notice, not the output
			return
		}
		code, err := strconv.Atoi(m[1])
		if err != nil {
			rec.ev.Reason = "unknown-shape"
			return
		}
		in.Command, in.ExitCode = command, &code
	}
	if path, spilled := copilotSpillPath(text); spilled {
		// Copilot replaced a huge shell output with a ~1KB stub and saved the whole
		// output to a temp file (its own spill, the analogue of Claude's persistedFull):
		// compress from the full text, and pass the stub through if the file is not ours to read.
		full, ok := readCopilotSpill(path, len(text))
		if !ok {
			rec.setIn(text, len(text), false)
			rec.ev.Reason = "spill-unreadable"
			return
		}
		in.Text = full
		rec.setIn(full, len(text), true)
	} else {
		rec.setIn(text, len(text), false)
	}
	opts, keep := compressOptions(parseFlags(args), root)
	d := compress.Decide(root, in, opts, keep)
	rec.setOut(d, d.Out)
	if !d.Changed {
		return
	}
	writeHookJSON(stdout, map[string]any{"modifiedResult": map[string]any{
		"resultType": "success", "textResultForLlm": d.Out}})
}

// copilotSpillRE finds the spill file in Copilot's "Output too large" stub
// ("Output too large to read at once (340.7 KB). Saved to: <path>").
var copilotSpillRE = regexp.MustCompile(`(?s)Output too large to read at once[^\n]*?Saved to:\s*(\S+)`)

const copilotSpillMax = 64 << 20

func copilotSpillPath(text string) (string, bool) {
	m := copilotSpillRE.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// readCopilotSpill reads Copilot's saved copy of a large output. The path comes
// from the tool result, so it is vetted like untrusted input: after symlink
// resolution it must be a regular, non-empty file we own, inside the system
// temp dir, UTF-8, at most 64MB and longer than the stub it replaces.
func readCopilotSpill(path string, stubLen int) (string, bool) {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return "", false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(real) {
		return "", false
	}
	if rel, err := filepath.Rel(tmp, real); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", false
	}
	st, err := os.Lstat(real)
	if err != nil || !st.Mode().IsRegular() || !ownedByMe(st) || st.Size() == 0 || st.Size() > copilotSpillMax {
		return "", false
	}
	b, err := os.ReadFile(real)
	if err != nil || !utf8.Valid(b) || len(b) <= stubLen {
		return "", false
	}
	return string(b), true
}

// copilotPreFields reads a Copilot preToolUse payload into the generic fields
// hookPreTool works with.
func copilotPreFields(stdin io.Reader) (tool string, input map[string]any, cwd, session string, ok bool) {
	p, ok := readCopilotPayload(stdin)
	if !ok {
		return "", nil, "", "", false
	}
	return p.ToolName, p.ToolArgs, p.Cwd, p.SessionID, true
}

// writeCopilotModifiedArgs answers preToolUse with the same arguments and one
// path replaced. No permissionDecision: Copilot's own permission flow still
// applies to the rewritten read; we never auto-approve anything.
func writeCopilotModifiedArgs(stdout io.Writer, in map[string]any, key, newPath string) {
	updated := map[string]any{}
	for k, v := range in {
		updated[k] = v
	}
	updated[key] = newPath
	writeHookJSON(stdout, map[string]any{"modifiedArgs": updated})
}

// copilotImageDirName is the per-user directory name under the system temp dir.
func copilotImageDirName() string {
	name := "ctx-optimize-copilot"
	if uid := os.Getuid(); uid >= 0 {
		name += "-" + strconv.Itoa(uid)
	}
	return name
}

// copilotImageRoot is the pseudo store root under which Copilot's image copies
// live. Copilot limits file access to the working directory and the system
// temp directory (copilot help permissions): a rewritten path anywhere else
// raises a permission request, which -p denies and an interactive session
// shows for a path the user never named (verified on 1.0.117). So the copy
// goes to <tmp>/ctx-optimize-copilot-<uid>/artifacts/images, same layout, same
// content-addressed names and keep-days pruning as the store. "" when the
// directory cannot be trusted (a symlink, or owned by someone else): the image
// then goes through unchanged.
func copilotImageRoot() string {
	root := filepath.Join(os.TempDir(), copilotImageDirName())
	st, err := os.Lstat(root)
	switch {
	case err == nil:
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() || !ownedByMe(st) {
			return ""
		}
	case os.IsNotExist(err):
		if os.MkdirAll(root, 0o700) != nil {
			return ""
		}
	default:
		return ""
	}
	return root
}

// copilotFileScopeNote is the stats reason when a card was asked for.
const copilotFileScopeNote = "host-file-scope"
