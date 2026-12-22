package app

import (
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg" // decoders for recordVariantRead
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/imgcard"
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
	if hostFlag(args) == agyHostName { // camelCase payload, overwrite reply (ADR 2026-12-07-agy-host, EXPERIMENTAL)
		hookPreToolAgy(args, stdout, stdin)
		return
	}
	var p struct {
		ToolName   string         `json:"tool_name"`
		ToolInput  map[string]any `json:"tool_input"`
		Cwd        string         `json:"cwd"`
		Transcript string         `json:"transcript_path"`
		SessionID  string         `json:"session_id"`
	}
	isCopilot := hostFlag(args) == copilotHostName // camelCase payload, modifiedArgs reply (ADR 2026-12-06-copilot-host)
	var raw []byte
	if isCopilot {
		var ok bool
		if p.ToolName, p.ToolInput, p.Cwd, p.SessionID, ok = copilotPreFields(stdin); !ok {
			return
		}
	} else {
		var err error
		raw, err = io.ReadAll(stdin)
		if err != nil || json.Unmarshal(raw, &p) != nil {
			return
		}
	}
	if p.ToolInput == nil || !isImageReadTool(p.ToolName) {
		return
	}
	// reply answers with the host's own shape: Claude/Devin/Karya updatedInput, Copilot modifiedArgs.
	reply := func(key, newPath string) {
		if isCopilot {
			writeCopilotModifiedArgs(stdout, p.ToolInput, key, newPath)
			return
		}
		writeUpdatedInput(stdout, p.ToolInput, key, newPath)
	}
	if devinRunsItsOwn(args, p.Transcript, "PreToolUse", skills.DevinPreToolCommand) {
		return
	}
	hookCwd = p.Cwd
	defer func() { hookCwd = "" }()
	// image rows say who made the call; the shrink itself does not depend on it (ADR 2026-12-22)
	hookOrigin = toolCallOrigin(hookHost(parseFlags(args), p.Transcript), raw)
	defer func() { hookOrigin = originUnknown }()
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
	cfg := imageSettings(root, 0)
	host := hookHost(f, p.Transcript)
	// Copilot reads only the working directory and the system temp directory: its copy
	// lives under a temp-dir pseudo root, not the store (copilotImageRoot).
	shrinkRoot := root
	if isCopilot {
		if shrinkRoot = copilotImageRoot(); shrinkRoot == "" {
			return
		}
	}
	// A read of anything we wrote (a menu copy, the full copy) goes through
	// untouched, before any mode logic: this is what keeps the model's own
	// follow-up read from being turned into a card again.
	if imgshrink.Inside(root, path) || (isCopilot && imgshrink.Inside(shrinkRoot, path)) {
		recordVariantRead(args, p.SessionID, p.Transcript, path)
		return
	}
	if cfg.mode == "off" {
		return
	}
	st := imageStat{mode: cfg.mode}
	if cfg.mode == "ocr" {
		if isCopilot {
			st.fallback = copilotFileScopeNote // the card's menu copies would sit outside Copilot's file scope
		} else if cardCapableTool(p.ToolName) {
			card, cerr := buildCard(root, path, p.Cwd, host, cfg)
			if cerr == nil {
				st.reason, st.engine, st.ms, st.ocrLines, st.recPct, st.cardBytes = "card", card.Engine, card.MS, card.OCRLines, card.RecPct, card.Bytes
				st.fromW, st.fromH, st.bytesIn = card.W, card.H, card.SrcBytes
				st.tokensAfter = card.Tokens
				recordImage(args, p.SessionID, p.Transcript, st)
				compress.Enforce(root, cfg.keep, storeCapMB(root), "images/"+filepath.Base(card.Path))
				reply(key, card.Path)
				return
			}
			st.fallback = imgcard.ReasonOf(cerr)
			if errors.Is(cerr, errOCRUnavailable) {
				st.fallback = "ocr-unavailable"
			}
		} else {
			st.fallback = "tool-not-text" // view_image-style tools cannot open a text card
		}
	}
	res := imgshrink.Shrink(shrinkRoot, path, cfg.edge, cfg.keep)
	st.reason, st.fromW, st.fromH, st.toW, st.toH, st.bytesIn, st.bytesOut = imgshrink.StatReason(res), res.FromW, res.FromH, res.ToW, res.ToH, res.BytesIn, res.BytesOut
	if !res.Changed {
		st.toW, st.toH = res.FromW, res.FromH
		recordImage(args, p.SessionID, p.Transcript, st)
		return
	}
	recordImage(args, p.SessionID, p.Transcript, st)
	// The cap counts the copy just made with everything else, oldest first (Copilot's copies
	// sit in the temp dir, pruned by keep_days inside Shrink, not in the store).
	if !isCopilot {
		compress.Enforce(root, cfg.keep, storeCapMB(root), "images/"+filepath.Base(res.Path))
	}
	reply(key, res.Path)
}

// writeUpdatedInput answers PreToolUse with the same tool input and one path
// replaced. No permissionDecision: the host's own permission flow still
// applies to the (rewritten) read; we never auto-approve anything.
func writeUpdatedInput(stdout io.Writer, in map[string]any, key, newPath string) {
	updated := map[string]any{}
	for k, v := range in {
		updated[k] = v
	}
	updated[key] = newPath
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PreToolUse",
		"updatedInput":  updated,
	}})
}

// cardCapableTool is a read tool that can open a text file (Claude Read, Devin
// read). view_image-style tools only open images, so they get the shrunk copy.
func cardCapableTool(name string) bool {
	switch strings.ToLower(name) {
	case "read", "read_file":
		return true
	}
	return false
}

// hookHost names the host a hook call came from: devin when the hook is the
// flagged Devin entry or Devin runs the Claude one, karya, else claude.
func hookHost(f *flags, transcript string) string {
	if h := f.strs["host"]; h == "karya" || h == "opencode" {
		return h
	}
	if f.strs["host"] == copilotHostName {
		return copilotHostName
	}
	if f.strs["host"] == "devin" || (os.Getenv("DEVIN_PROJECT_DIR") != "" && transcript == "") {
		return "devin"
	}
	return "claude"
}

// unsupportedImagePath is an image type we deliberately pass through unchanged.
func unsupportedImagePath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".heif":
		return true
	}
	return false
}

// imageStat is one image decision's numbers (ADR 2026-11-28-image-status,
// ADR 56). Numbers and enums only: never OCR text, a path or the command.
type imageStat struct {
	reason                 string
	fromW, fromH, toW, toH int
	bytesIn, bytesOut      int
	mode, engine, fallback string
	ms, ocrLines, recPct   int
	cardBytes, pct         int
	tokensAfter            int // > 0 overrides the estimate from the dimensions (a card is text)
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
	_, keep := compressOptions(f, root)
	after := imgshrink.EstTokens(s.toW, s.toH)
	if s.tokensAfter > 0 {
		after = s.tokensAfter
	}
	compressstats.Record(root, keep, compressstats.Event{Kind: "image", Host: hookHost(f, transcript), Origin: string(hookOrigin),
		Session: compressstats.SessionID(session), Reason: s.reason,
		FromW: s.fromW, FromH: s.fromH, ToW: s.toW, ToH: s.toH,
		TokensBefore: imgshrink.EstTokens(s.fromW, s.fromH), TokensAfter: after,
		BytesIn: s.bytesIn, BytesOut: s.bytesOut,
		Mode: s.mode, Engine: s.engine, MS: s.ms, OCRLines: s.ocrLines, RecPct: s.recPct, CardBytes: s.cardBytes, Pct: s.pct, Fallback: s.fallback})
}

// recordVariantRead logs a read of one of the menu's copies with its
// percentage. The cost of that copy is added (tokens_before is 0), so the
// card's saving nets out against what the model went on to read.
func recordVariantRead(args []string, session, transcript, path string) {
	pct, _, ok := imgcard.VariantPct(path)
	if !ok {
		return // the card itself, or any other file we wrote: not an image decision
	}
	st := imageStat{reason: "variant", pct: pct, mode: "ocr"}
	if fh, err := os.Open(path); err == nil {
		if c, _, err := image.DecodeConfig(fh); err == nil {
			st.toW, st.toH = c.Width, c.Height
		}
		fh.Close()
	}
	recordImage(args, session, transcript, st)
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
	c := imageSettings(root, edge)
	return c.edge, c.keep
}

// imageCfg is every compress.image_* setting after the global and repo layers.
type imageCfg struct {
	mode, engine, command, format string
	timeoutMS                     int
	variants, gray                string
	floor, edge, keep             int
}

// imageSettings resolves the image settings with their defaults; an explicit
// edge (> 0) wins over compress.image_max_edge.
func imageSettings(root string, edge int) imageCfg {
	c := imageCfg{mode: "shrink", engine: "auto", format: "text", variants: imgcard.DefaultVariants, floor: imgcard.DefaultFloor}
	if g, err := store.LoadGlobalConfig(root); err == nil {
		if cc := withProject(g.Compress); cc != nil {
			if edge <= 0 {
				edge = cc.ImageMaxEdge
			}
			c.keep = cc.KeepDays
			for _, s := range []struct {
				dst *string
				v   string
			}{{&c.mode, cc.ImageMode}, {&c.engine, cc.ImageOCREngine}, {&c.format, cc.ImageOCRFormat}, {&c.variants, cc.ImageVariants}} {
				if s.v != "" {
					*s.dst = s.v
				}
			}
			c.gray = cc.ImageGray
			c.timeoutMS = cc.ImageOCRTimeoutMS
			if cc.ImageSmallFloor > 0 {
				c.floor = cc.ImageSmallFloor
			}
		}
		// The command comes from the machine config only, never a repo.
		if g.Compress != nil {
			c.command = g.Compress.ImageOCRCommand
		}
	}
	if edge <= 0 {
		edge = imgshrink.DefaultEdge
	}
	c.edge = edge
	return c
}
