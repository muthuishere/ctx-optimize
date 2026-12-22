package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// AGY (Google Antigravity CLI) host adapter, EXPERIMENTAL (ADR 2026-12-07-agy-host).
// Verified on agy 1.5.25 (internal/app/testdata/agy/1.5.25): a PostToolUse command
// hook gets camelCase JSON on stdin ({toolCall{id,name,args}, result, error,
// artifactDirectoryPath, cwd, conversationId, rootConversationId, ...}) and answers
// {"overwriteResult": "<text>"} to replace what the model sees. AGY truncates a long
// result itself BEFORE the hook runs and names the whole output in a file under its
// own brain dir; that file is followed (and vetted) so the decision is made on the
// real output. No logic lives here: the decision is compress.Decide, like every host.

const agyHostName = "agy"

// agyAllowed: the built-ins whose output is data. Edits, subagents, browser and
// MCP tools carry an action result and pass through untouched.
func agyAllowed(tool string) bool {
	switch tool {
	case "run_command", "read_file", "view_file", "grep_search", "find_by_name", "list_dir", "read_url_content":
		return true
	}
	return false
}

func agyStatsTool(tool string) string {
	switch tool {
	case "run_command":
		return "shell"
	case "read_file", "view_file":
		return "read"
	case "grep_search":
		return "grep"
	case "find_by_name":
		return "glob"
	case "read_url_content":
		return "webfetch"
	}
	return "other"
}

type agyPayload struct {
	Cwd        string  `json:"cwd"`
	Conv       string  `json:"conversationId"`
	Root       string  `json:"rootConversationId"`
	Artifact   string  `json:"artifactDirectoryPath"`
	Transcript string  `json:"transcriptPath"`
	Result     *string `json:"result"`
	Error      string  `json:"error"`
	ToolCall   struct {
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"toolCall"`
}

var (
	agyExitRE  = regexp.MustCompile(`(?m)^Command exited with code (-?[0-9]+)\.`)
	agyTruncRE = regexp.MustCompile(`^The tool's output was truncated due to being too long\. You can find the full output in a file at file://([^\n]+?)\.\n`)
	agyOutHead = regexp.MustCompile(`(?s)^Command exited with code -?[0-9]+\.\s*\n\s*Command output:\n`)
)

const agySpillMax = 64 << 20

func hookPostToolAgy(args []string, stdout io.Writer, stdin io.Reader) {
	var p agyPayload
	raw, err := io.ReadAll(stdin)
	if err != nil || json.Unmarshal(raw, &p) != nil || p.ToolCall.Name == "" {
		return
	}
	hookCwd = p.Cwd
	defer func() { hookCwd = "" }()
	command, _ := p.ToolCall.Args["CommandLine"].(string)
	sess := p.Root
	if sess == "" {
		sess = p.Conv
	}
	hookOrigin = toolCallOrigin(agyHostName, raw)
	defer func() { hookOrigin = originUnknown }()
	if hookOrigin == originScript && hookSwitchOn(args, switches.InputCompression, p.Cwd) {
		recordScriptInternalAgy(args, sess, p, command)
		return
	}
	rec := newHookRec(args, agyHostName, sess, agyStatsTool(p.ToolCall.Name), command)
	defer rec.flush()
	if !hookSwitchOn(args, switches.InputCompression, p.Cwd) {
		rec.ev.Reason = "disabled"
		return
	}
	if p.Result == nil {
		rec.ev.Reason = "unknown-shape"
		return
	}
	if p.Error != "" {
		rec.ev.Reason = "tool-failed" // an error always reaches the model whole
		return
	}
	if !agyAllowed(p.ToolCall.Name) {
		rec.ev.Reason = "tool-not-allowed"
		return
	}
	root := rec.root
	if root == "" {
		rec.ev.Reason = "no-store"
		return
	}
	if touchesArtifacts(root, p.ToolCall.Args) {
		rec.artifactRead(root, p.ToolCall.Args, len(*p.Result))
		return
	}
	text := *p.Result
	in := compress.Input{Text: text}
	if p.ToolCall.Name == "run_command" {
		m := agyExitRE.FindStringSubmatch(text)
		if m == nil {
			rec.ev.Reason = "not-final" // a backgrounded command: a notice, not the output
			return
		}
		code, err := strconv.Atoi(m[1])
		if err != nil {
			rec.ev.Reason = "unknown-shape"
			return
		}
		in.Command, in.ExitCode = command, &code
		if loc := agyOutHead.FindStringIndex(text); loc != nil {
			in.Text = text[loc[1]:] // the exit status is reported by the preview; AGY's header is not output
		}
	}
	shown, spilled := len(text), false
	if sm := agyTruncRE.FindStringSubmatch(text); sm != nil {
		full, ok := readAgySpill(sm[1], p.Artifact)
		if !ok {
			rec.setIn(text, len(text), false)
			rec.ev.Reason = "spill-unreadable"
			return
		}
		spilled = true
		in.Text = full
	}
	rec.setIn(in.Text, shown, spilled)
	opts, keep := compressOptions(parseFlags(args), root)
	d := compress.Decide(root, in, opts, keep)
	// AGY cuts a long result itself before we run (10240 B on 1.6.2): a preview of
	// the whole spill file that is not smaller than that cut text would ADD context.
	if d.Changed && len(d.Out) >= shown {
		rec.ev.Reason = "not-smaller"
		return
	}
	rec.setOut(d, d.Out)
	if !d.Changed {
		return
	}
	writeHookJSON(stdout, map[string]any{"overwriteResult": d.Out})
}

// recordScriptInternalAgy is recordScriptInternal for agy's payload: the result
// is a plain string, and only command output gets sizes.
func recordScriptInternalAgy(args []string, session string, p agyPayload, command string) {
	rec := newHookRec(args, agyHostName, session, agyStatsTool(p.ToolCall.Name), command)
	if p.ToolCall.Name == "run_command" && p.Result != nil {
		n := len(*p.Result)
		rec.ev.BytesIn, rec.ev.BytesShown, rec.ev.BytesOut = n, n, n
	}
	rec.ev.Reason = "script-internal"
	rec.flush()
}

// readAgySpill reads AGY's own full-output file. It is believed only when it sits
// under the conversation's artifact directory the payload names, is a regular file
// (not a symlink) and is within the size cap: a hook payload never gets to point the
// reader at an arbitrary path. The "Command exited ..." header AGY writes into the
// notice is not part of what the model needs, so a leading one is dropped.
func readAgySpill(path, artifactDir string) (string, bool) {
	if artifactDir == "" || !filepath.IsAbs(path) {
		return "", false
	}
	clean := filepath.Clean(path)
	base := filepath.Clean(artifactDir) + string(os.PathSeparator)
	if !strings.HasPrefix(clean, base) || !strings.HasSuffix(clean, "output.txt") {
		return "", false
	}
	fi, err := os.Lstat(clean)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > agySpillMax {
		return "", false
	}
	b, err := os.ReadFile(clean)
	if err != nil {
		return "", false
	}
	s := string(b)
	if loc := agyOutHead.FindStringIndex(s); loc != nil {
		s = s[loc[1]:]
	}
	return s, true
}
