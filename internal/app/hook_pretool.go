package app

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/imgshrink"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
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
	}
	if json.Unmarshal(raw, &p) != nil || p.ToolInput == nil || !isImageReadTool(p.ToolName) {
		return
	}
	if devinRunsItsOwn(args, p.Transcript, "PreToolUse", skills.DevinPreToolCommand) {
		return
	}
	key, path := "", ""
	for _, k := range []string{"file_path", "path"} {
		if s, ok := p.ToolInput[k].(string); ok && s != "" {
			key, path = k, s
			break
		}
	}
	if key == "" || !imgshrink.IsImagePath(path) {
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
	if !res.Changed {
		return
	}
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
	if g, err := store.LoadGlobalConfig(root); err == nil && g.Compress != nil {
		if edge <= 0 {
			edge = g.Compress.ImageMaxEdge
		}
		keep = g.Compress.KeepDays
	}
	if edge <= 0 {
		edge = imgshrink.DefaultEdge
	}
	return edge, keep
}
