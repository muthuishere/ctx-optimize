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
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// hookPreTool answers PreToolUse for an agent reading an image file (Claude
// Read, Devin read/view_image; ADR 55). When the image's long edge is over
// compress.image_max_edge it rewrites updatedInput's path to a shrunk copy under
// <store>/artifacts/images, so the model is sent fewer image tokens. The user's
// file is never touched. Anything unexpected is a silent pass-through: no output,
// the host runs the original call.
func hookPreTool(args []string, stdout io.Writer, stdin io.Reader) {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return
	}
	var p struct {
		ToolName   string         `json:"tool_name"`
		ToolInput  map[string]any `json:"tool_input"`
		Cwd        string         `json:"cwd"`
		Transcript string         `json:"transcript_path"`
		SessionID  string         `json:"session_id"`
	}
	if json.Unmarshal(raw, &p) != nil || p.ToolInput == nil || !isImageReadTool(p.ToolName) {
		return
	}
	if devinRunsItsOwn(args, p.Transcript, "PreToolUse", skills.DevinPreToolCommand) {
		return
	}
	hookCwd = p.Cwd
	defer func() { hookCwd = "" }()
	if !hookSwitchOn(args, switches.ImageCompression, p.Cwd) {
		return // config image_compression/all is off: the image goes through as-is
	}
	key, path := "", ""
	for _, k := range []string{"file_path", "path"} {
		if s, ok := p.ToolInput[k].(string); ok && s != "" {
			key, path = k, s
			break
		}
	}
	if key == "" || !(imgshrink.IsImagePath(path) || unsupportedImagePath(path)) {
		return
	}
	if unsupportedImagePath(path) {
		recordImage(args, p.SessionID, p.Transcript, imageStat{reason: "unsupported"})
		return
	}
	if strings.HasPrefix(path, "~/") {
		return // the host expands this; we do not guess
	}
	if !filepath.IsAbs(path) {
		if p.Cwd == "" {
			return
		}
		path = filepath.Join(p.Cwd, path)
	}
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	edge, keep := imageOptions(root, 0)
	res := imgshrink.Shrink(root, path, edge, keep)
	st := imageStat{reason: imgshrink.StatReason(res), fromW: res.FromW, fromH: res.FromH, toW: res.ToW, toH: res.ToH, bytesIn: res.BytesIn, bytesOut: res.BytesOut}
	if !res.Changed {
		st.toW, st.toH = res.FromW, res.FromH
		recordImage(args, p.SessionID, p.Transcript, st)
		return
	}
	recordImage(args, p.SessionID, p.Transcript, st)
	// The cap counts the copy just made with everything else, oldest first.
	compress.Enforce(root, keep, storeCapMB(root), "images/"+filepath.Base(res.Path))
	updated := map[string]any{}
	for k, v := range p.ToolInput {
		updated[k] = v
	}
	updated[key] = res.Path
	// No permissionDecision: the host's own permission flow still applies to
	// the (rewritten) read; we never auto-approve anything.
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PreToolUse",
		"updatedInput":  updated,
	}})
}

// unsupportedImagePath is an image type we deliberately pass through unchanged.
func unsupportedImagePath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".heif":
		return true
	}
	return false
}

// imageStat is one image decision's numbers (ADR 2026-11-28-image-status).
type imageStat struct {
	reason                 string
	fromW, fromH, toW, toH int
	bytesIn, bytesOut      int
}

// recordImage appends one numbers-only "image" event to compress.ndjson. It
// never touches stdout and never creates a store; the host is devin when the
// hook is the flagged Devin entry or Devin runs the Claude one.
func recordImage(args []string, session, transcript string, s imageStat) {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	if !auditOn(root) {
		return // measurement is off: no row, no token estimate
	}
	host := "claude"
	if f.strs["host"] == "karya" {
		host = "karya"
	} else if f.strs["host"] == "devin" || (os.Getenv("DEVIN_PROJECT_DIR") != "" && transcript == "") {
		host = "devin"
	}
	_, keep := compressOptions(f, root)
	compressstats.Record(root, keep, compressstats.Event{Kind: "image", Host: host,
		Session: compressstats.SessionID(session), Reason: s.reason,
		FromW: s.fromW, FromH: s.fromH, ToW: s.toW, ToH: s.toH,
		TokensBefore: imgshrink.EstTokens(s.fromW, s.fromH), TokensAfter: imgshrink.EstTokens(s.toW, s.toH),
		BytesIn: s.bytesIn, BytesOut: s.bytesOut})
}

// storeCapMB is compress.max_store_mb (0 = the default).
func storeCapMB(root string) int {
	if g, err := store.LoadGlobalConfig(root); err == nil && g.Compress != nil {
		return g.Compress.MaxStoreMB
	}
	return 0
}

// isImageReadTool matches the file-reading tools of the supported hosts.
func isImageReadTool(name string) bool {
	switch strings.ToLower(name) {
	case "read", "view_image", "read_file", "view":
		return true
	}
	return false
}

// imageOptions resolves compress.image_max_edge and compress.keep_days from the
// global config; an explicit edge (> 0) wins.
func imageOptions(root string, edge int) (int, int) {
	keep := 0
	if g, err := store.LoadGlobalConfig(root); err == nil {
		if c := withProject(g.Compress); c != nil {
			if edge <= 0 {
				edge = c.ImageMaxEdge
			}
			keep = c.KeepDays
		}
	}
	if edge <= 0 {
		edge = imgshrink.DefaultEdge
	}
	return edge, keep
}
