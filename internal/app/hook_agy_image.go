package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/imgshrink"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// hookPreToolAgy is the agy image lane (ADR 2026-12-07-agy-host), OFF unless the
// machine says compress.agy_image = on. It answers {"overwrite":{"Path":copy}}
// with NO decision, so it never approves anything. AGY checks permission rules
// against the REWRITTEN arguments (measured on 1.6.2: a deny rule on the original
// path does not stop the copy), so every doubt is a silent pass-through: an empty
// reply, and AGY runs the original call under the user's own rules.
type agyPrePayload struct {
	Cwd        string   `json:"cwd"`
	Workspaces []string `json:"workspacePaths"`
	Conv       string   `json:"conversationId"`
	Root       string   `json:"rootConversationId"`
	Transcript string   `json:"transcriptPath"`
	ToolCall   struct {
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"toolCall"`
}

func hookPreToolAgy(args []string, stdout io.Writer, stdin io.Reader) {
	var p agyPrePayload
	raw, err := io.ReadAll(stdin)
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return
	}
	hookCwd = p.Cwd
	defer func() { hookCwd = "" }()
	hookOrigin = toolCallOrigin(agyHostName, raw)
	defer func() { hookOrigin = originUnknown }()
	path, _ := p.ToolCall.Args["Path"].(string)
	if p.ToolCall.Name != "read_file" || !imgshrink.IsImagePath(path) {
		hookShuntAgy(args, &p, stdout)
		return
	}
	if !hookSwitchOn(args, switches.ImageCompression, p.Cwd) {
		return
	}
	root, err := store.Root(parseFlags(args).strs["store"])
	if err != nil {
		return
	}
	if g, err := store.LoadGlobalConfig(root); err != nil || g.Compress == nil || g.Compress.AgyImage != "on" {
		return
	}
	if !filepath.IsAbs(path) {
		if p.Cwd == "" || strings.HasPrefix(path, "~") {
			return
		}
		path = filepath.Join(p.Cwd, path)
	}
	sess := p.Root
	if sess == "" {
		sess = p.Conv
	}
	cfg := imageSettings(root, 0)
	skip := func(why string) {
		recordAgyImage(root, cfg.keep, sess, compressstats.Event{Reason: why})
	}
	if imgshrink.Inside(root, path) {
		return // our own copy
	}
	real, ok := agyInsideWorkspace(path, p.Workspaces)
	if !ok {
		skip("outside-workspace")
		return
	}
	if why := agyReadRestricted(append(append([]string{}, p.Workspaces...), p.Cwd)); why != "" {
		skip(why)
		return
	}
	res := imgshrink.Shrink(root, real, cfg.edge, cfg.keep)
	ev := compressstats.Event{Reason: imgshrink.StatReason(res), FromW: res.FromW, FromH: res.FromH,
		ToW: res.ToW, ToH: res.ToH, BytesIn: res.BytesIn, BytesOut: res.BytesOut, Mode: "shrink"}
	if !res.Changed {
		ev.ToW, ev.ToH = res.FromW, res.FromH
		recordAgyImage(root, cfg.keep, sess, ev)
		return
	}
	recordAgyImage(root, cfg.keep, sess, ev)
	compress.Enforce(root, cfg.keep, storeCapMB(root), "images/"+filepath.Base(res.Path))
	writeHookJSON(stdout, map[string]any{"overwrite": map[string]any{"Path": res.Path}})
}

// recordAgyImage writes the audit row. No token numbers: image token saving on
// agy has not been measured on a real model, so none is claimed.
func recordAgyImage(root string, keep int, session string, ev compressstats.Event) {
	if !auditOn(root) {
		return
	}
	ev.Kind, ev.Host, ev.Session = "image", agyHostName, compressstats.SessionID(session)
	ev.Origin = string(hookOrigin)
	compressstats.Record(root, keep, ev)
}

// agyInsideWorkspace resolves path and the workspaces through symlinks and
// reports the real path when it is a regular file under one of them.
func agyInsideWorkspace(path string, workspaces []string) (string, bool) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	if fi, err := os.Stat(real); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	for _, w := range workspaces {
		if !filepath.IsAbs(w) {
			continue
		}
		rw, err := filepath.EvalSymlinks(w)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(rw, real)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return real, true
		}
	}
	return "", false
}
