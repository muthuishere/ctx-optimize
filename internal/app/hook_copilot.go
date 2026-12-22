package app

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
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
	SessionID   string          `json:"sessionId"`
	Cwd         string          `json:"cwd"`
	ToolName    string          `json:"toolName"`
	ToolArgsRaw json.RawMessage `json:"toolArgs"`
	ToolArgs    map[string]any  `json:"-"` // toolArgsMap(ToolArgsRaw): an object, or a JSON object carried in a string
	ToolResult  *struct {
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
	p.ToolArgs = copilotToolArgsMap(p.ToolArgsRaw)
	return p, true
}

// copilotToolArgsMap reads toolArgs as an object. Copilot's docs type the field
// unknown, and the 1.0.117 payloads carry an object, but a string holding a JSON
// object (and a null) are parsed too instead of silently losing the command.
func copilotToolArgsMap(raw json.RawMessage) map[string]any {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	switch raw[0] {
	case '{':
		if json.Unmarshal(raw, &m) != nil {
			return nil
		}
	case '"':
		var s string
		if json.Unmarshal(raw, &s) != nil || json.Unmarshal([]byte(s), &m) != nil {
			return nil
		}
	}
	return m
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
	// Copilot's file scope is the working dir and the system temp dir, and its shell is denied a path outside
	// them (proven by the e2e: the preview's read-lines on a store under the home directory is refused in -p).
	// So a Copilot result's saved original lives in the same temp root as the shrunk images, and the preview
	// names a read-lines command that reaches it (--store).
	artRoot := copilotImageRoot()
	if artRoot == "" {
		rec.ev.Reason = copilotFileScopeNote
		return
	}
	if touchesArtifacts(root, p.ToolArgs) {
		rec.artifactRead(root, p.ToolArgs, len(*p.ToolResult.Text))
		return
	}
	if touchesArtifacts(artRoot, p.ToolArgs) {
		rec.artifactRead(artRoot, p.ToolArgs, len(*p.ToolResult.Text))
		return
	}
	text := *p.ToolResult.Text
	in := compress.Input{Text: text, ReadCmd: copilotReadCmd(artRoot)}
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
	spillBytes := 0
	if copilotShell(p.ToolName) && strings.HasPrefix(text, copilotSpillPrefix) {
		// Copilot replaced a huge shell output with a ~1KB stub and saved the whole output to a temp file
		// (its own spill, the analogue of Claude's persistedFull). Only a result that IS that stub is
		// believed, and only a file Copilot could have written: anything else is ordinary text.
		if path, preview, isStub := copilotSpillStub(text); isStub {
			full, ok := readCopilotSpill(path, len(text), preview)
			if !ok {
				rec.setIn(text, len(text), false)
				rec.ev.Reason = "spill-unreadable"
				return
			}
			in.Text, spillBytes = full, len(text)
		}
	}
	if spillBytes > 0 {
		rec.setIn(in.Text, spillBytes, true)
	} else {
		rec.setIn(text, len(text), false)
	}
	opts, keep := compressOptions(parseFlags(args), root)
	d := compress.Decide(artRoot, in, opts, keep)
	rec.setOut(d, d.Out)
	if !d.Changed {
		return
	}
	writeHookJSON(stdout, map[string]any{"modifiedResult": map[string]any{
		"resultType": "success", "textResultForLlm": d.Out}})
}

// Copilot's spill stub, verified on 1.0.117 (testdata/copilot/1.0.117/postToolUse-bash-spill.json):
//
//	Output too large to read at once (340.7 KB). Saved to: <tmp>/<ms>-copilot-tool-output-<pid>-<uuid>.txt
//	Consider using tools like grep ...
//
//	Preview (first 500 chars):
//	<the first 500 characters of the saved file>
//
//	<shellId: N completed with exit code C>
const (
	copilotSpillPrefix = "Output too large to read at once ("
	copilotPreviewMin  = 400 // a real preview is Copilot's "first 500 chars"; a tiny one binds nothing
	copilotStubMax     = 4096
	copilotSpillMax    = 64 << 20
	copilotSpillMaxAge = time.Hour
	copilotClockSkew   = 5 * time.Minute // a modification time further in the future than this is refused
)

var (
	copilotSpillHead     = regexp.MustCompile(`^Output too large to read at once \([0-9][0-9.,]*\s?[A-Za-z]{1,2}\)\. Saved to: ([^\n]+)\n`)
	copilotPreviewRE     = regexp.MustCompile(`\nPreview \(first ([0-9]+) chars\):\n`)
	copilotSpillFileName = regexp.MustCompile(`^[0-9]{10,}-copilot-tool-output-[0-9]+-[0-9A-Fa-f-]{8,}\.txt$`)
	// copilotAfterLstat is a test seam between the vetting stat and the open.
	copilotAfterLstat func()
)

// copilotSpillStub recognises a result that is, as a whole, Copilot's spill stub: it
// starts with the notice, is stub-sized, names exactly one saved file, carries the
// preview of that file and ends with the shell trailer. A notice that merely appears
// inside other text (a web page, a log, a grep hit) is not a stub.
func copilotSpillStub(text string) (path, preview string, ok bool) {
	if len(text) > copilotStubMax || strings.Count(text, "Saved to:") != 1 {
		return "", "", false
	}
	m := copilotSpillHead.FindStringSubmatch(text)
	loc := copilotShellTrailer.FindStringIndex(text)
	if m == nil || loc == nil || loc[0] < len(m[0]) {
		return "", "", false
	}
	body := text[len(m[0]):loc[0]]
	pm := copilotPreviewRE.FindStringSubmatchIndex(body)
	if pm == nil {
		return "", "", false
	}
	n, err := strconv.Atoi(body[pm[2]:pm[3]])
	rest := body[pm[1]:]
	// what Copilot prints is the first n characters, then one newline before the trailer
	if err != nil || n < copilotPreviewMin || !strings.HasSuffix(rest, "\n") {
		return "", "", false
	}
	preview = strings.TrimSuffix(rest, "\n")
	if len(utf16.Encode([]rune(preview))) != n {
		return "", "", false
	}
	return strings.TrimSpace(m[1]), preview, true
}

// readCopilotSpill reads Copilot's saved copy of a large output. The path comes from the
// tool result, so it is vetted as untrusted input: a file named the way Copilot names its
// spill files, directly in the system temp dir (after symlink resolution), a regular
// file (not a link) we own, written within the last hour, at most 64MB, UTF-8, longer than
// the stub, and starting with the very preview the stub carries. The vetted file is the one
// read: the handle is opened once and must be the same file as the checked path
// (os.SameFile), so a swap between the check and the read is refused.
func readCopilotSpill(path string, stubLen int, preview string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	base := filepath.Base(path)
	if !copilotSpillFileName.MatchString(base) {
		return "", false
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return "", false
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil || dir != tmp {
		return "", false
	}
	p := filepath.Join(dir, base)
	st, err := os.Lstat(p)
	if err != nil || !copilotSpillFileOK(st) {
		return "", false
	}
	if copilotAfterLstat != nil {
		copilotAfterLstat()
	}
	fh, err := copilotOpenNoBlock(p)
	if err != nil {
		return "", false
	}
	defer fh.Close()
	if fst, err := fh.Stat(); err != nil || !os.SameFile(st, fst) || !copilotSpillFileOK(fst) {
		return "", false
	}
	b, err := io.ReadAll(io.LimitReader(fh, copilotSpillMax+1))
	if err != nil || len(b) > copilotSpillMax || len(b) <= stubLen || !utf8.Valid(b) || !strings.HasPrefix(string(b), preview) {
		return "", false
	}
	return string(b), true
}

// copilotSpillFileOK is the per-file vetting, run on the path's Lstat and again on the opened handle: a regular
// file (never a FIFO, device or link), ours, with exactly ONE hard link (a hard link into the temp dir under
// Copilot's file name passes every other check), non-empty, at most 64 MB, and modified within the last hour
// (not in the future either, beyond a few minutes of clock skew).
func copilotSpillFileOK(fi os.FileInfo) bool {
	if !fi.Mode().IsRegular() || !ownedByMe(fi) || fi.Size() == 0 || fi.Size() > copilotSpillMax {
		return false
	}
	if n, ok := copilotLinkCount(fi); !ok || n != 1 {
		return false
	}
	age := time.Since(fi.ModTime())
	return age <= copilotSpillMaxAge && age >= -copilotClockSkew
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
	case os.IsNotExist(err):
		if os.MkdirAll(root, 0o700) != nil {
			return ""
		}
		// Re-check what is there now: between the Lstat and the mkdir another process may
		// have created the name (as a symlink, or a directory of its own).
		if st, err = os.Lstat(root); err != nil {
			return ""
		}
	default:
		return ""
	}
	if !copilotDirTrusted(st) {
		return ""
	}
	return root
}

// copilotReadCmd is the recovery command the preview names on Copilot: read-lines against the temp-dir
// store the original was saved in, every path inside the file scope of Copilot's shell.
func copilotReadCmd(artRoot string) func(path string, from, to int) string {
	return func(path string, from, to int) string {
		return "ctx-optimize read-lines " + copilotShellArg(path) + " --store " + copilotShellArg(artRoot) +
			" --from " + strconv.Itoa(from) + " --to " + strconv.Itoa(to)
	}
}

func copilotShellArg(s string) string {
	if strings.ContainsAny(s, " \t'\"") {
		return "\"" + s + "\""
	}
	return s
}

// copilotDirTrusted: a real directory (not a symlink), owned by us, and closed to everyone
// else (no group or other permission bits; not checked on Windows, which has no such bits).
func copilotDirTrusted(st os.FileInfo) bool {
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() || !ownedByMe(st) {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode().Perm()&0o077 == 0
}

// copilotFileScopeNote is the stats reason when a card was asked for.
const copilotFileScopeNote = "host-file-scope"
