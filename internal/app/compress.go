package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/projroot"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// hookCwd is the working directory a running hook was given by its host (the
// payload's cwd); empty means the process's own. It lets a repo's tuning
// (.ctxoptimize/config.json "compress") apply the way its switches do.
var hookCwd string

// projectCompress reads the "compress" block of the nearest .ctxoptimize/config.json
// above the hook's directory: one small JSON read, no process.
func projectCompress() *store.CompressConfig {
	dir := hookCwd
	if dir == "" {
		dir, _ = os.Getwd()
	}
	root, ok := projroot.Find(dir) // the one resolver every project read and write shares
	if !ok {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(projroot.RelConfig)))
	if err != nil {
		return nil
	}
	var p struct {
		Compress *store.CompressConfig `json:"compress"`
	}
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	return p.Compress
}

// withProject lets the repo's per-result values (lines, bytes, line_bytes,
// max_lines, image_max_edge, smart) beat the global ones. keep_days and
// max_store_mb are store-wide and stay global.
func withProject(g *store.CompressConfig) *store.CompressConfig {
	p := projectCompress()
	if p == nil {
		return g
	}
	var m store.CompressConfig
	if g != nil {
		m = *g
	}
	over := func(dst *int, v int) {
		if v > 0 {
			*dst = v
		}
	}
	over(&m.Lines, p.Lines)
	over(&m.Bytes, p.Bytes)
	over(&m.LineBytes, p.LineBytes)
	over(&m.MaxLines, p.MaxLines)
	over(&m.ImageMaxEdge, p.ImageMaxEdge)
	// ADR 56 image keys. image_ocr_command is deliberately NOT read from a repo:
	// a cloned repo must never choose a program the hook runs.
	overS := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	overS(&m.ImageMode, p.ImageMode)
	if p.ImageMode == "ocr" && g != nil && g.ImageMode == "off" {
		m.ImageMode = "off" // machine veto: a repo cannot turn OCR on over a global image-mode off (ADR 2026-12-06-config-scope, 2)
	}
	overS(&m.ImageOCREngine, p.ImageOCREngine)
	overS(&m.ImageOCRFormat, p.ImageOCRFormat)
	over(&m.ImageOCRTimeoutMS, p.ImageOCRTimeoutMS)
	overS(&m.ImageVariants, p.ImageVariants)
	over(&m.ImageSmallFloor, p.ImageSmallFloor)
	overS(&m.ImageGray, p.ImageGray)
	overS(&m.ShuntMode, p.ShuntMode) // ADR 2026-12-06 shunt gate
	over(&m.ShuntLines, p.ShuntLines)
	over(&m.ShuntBytes, p.ShuntBytes)
	if p.Smart != nil {
		s := store.CompressSmart{}
		if m.Smart != nil {
			s = *m.Smart
		}
		if p.Smart.TestRun != nil {
			s.TestRun = p.Smart.TestRun
		}
		if p.Smart.Diagnostics != nil {
			s.Diagnostics = p.Smart.Diagnostics
		}
		if p.Smart.Listing != nil {
			s.Listing = p.Smart.Listing
		}
		if p.Smart.Collapse != nil {
			s.Collapse = p.Smart.Collapse
		}
		m.Smart = &s
	}
	return &m
}

// compressOptions resolves the tuning (global config, then the repo's per-result
// values), then lets flags override it for one call.
func compressOptions(f *flags, storeRoot string) (compress.Options, int) {
	var o compress.Options
	keep := 0
	if g, err := store.LoadGlobalConfig(storeRoot); err == nil {
		c := withProject(g.Compress)
		if c != nil {
			o = compress.Options{Lines: c.Lines, Bytes: c.Bytes, LineBytes: c.LineBytes, MaxLines: c.MaxLines, MaxStoreMB: c.MaxStoreMB, Off: smartOff(c.Smart)}
			keep = c.KeepDays
		}
	}
	num := func(name string, dst *int) {
		if v, err := strconv.Atoi(f.strs[name]); err == nil && v > 0 {
			*dst = v
		}
	}
	num("lines", &o.Lines)
	num("bytes", &o.Bytes)
	num("line-bytes", &o.LineBytes)
	num("max-lines", &o.MaxLines)
	return o, keep
}

// smartOff maps the config's smart switches (nil = on) to opt-outs.
func smartOff(s *store.CompressSmart) compress.Off {
	if s == nil {
		return compress.Off{}
	}
	off := func(p *bool) bool { return p != nil && !*p }
	return compress.Off{TestRun: off(s.TestRun), Diagnostics: off(s.Diagnostics), Listing: off(s.Listing), Collapse: off(s.Collapse)}
}

// cmdCompress is the direct form of the shared implementation the post-tool
// hook also calls (compress.Process). It NEVER fails a tool result: an
// unreadable store, a write error or any surprise prints the input unchanged.
func cmdCompress(args []string, stdout io.Writer, stdin io.Reader) error {
	f := parseFlags(args)
	var text []byte
	var err error
	if p := f.strs["file"]; p != "" {
		text, err = os.ReadFile(p)
	} else {
		text, err = io.ReadAll(stdin)
	}
	if err != nil {
		return err
	}
	in := compress.Input{Command: f.strs["command"], Text: string(text)}
	if v, perr := strconv.Atoi(f.strs["exit-code"]); perr == nil {
		in.ExitCode = &v
	}
	out, changed, artifact := string(text), false, ""
	if root, rerr := store.Root(f.strs["store"]); rerr == nil {
		opts, keep := compressOptions(f, root)
		out, changed, artifact = compress.Process(root, in, opts, keep)
	}
	if f.bools["json"] {
		return json.NewEncoder(stdout).Encode(map[string]any{"text": out, "changed": changed, "artifact": artifact})
	}
	_, err = io.WriteString(stdout, out)
	return err
}

// cmdReadLines returns exact original lines of a saved artifact. Only files in
// the artifact directory are readable, and the answer is never compressed.
func cmdReadLines(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) != 1 {
		return fmt.Errorf("usage: read-lines <artifact> --from N [--to M]")
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	from, err := strconv.Atoi(f.strs["from"])
	if err != nil || from < 1 {
		return fmt.Errorf("--from N (a line number >= 1) is required")
	}
	to := from
	if v := f.strs["to"]; v != "" {
		if to, err = strconv.Atoi(v); err != nil {
			return fmt.Errorf("--to must be a line number")
		}
	}
	text, err := compress.Open(root, f.args[0])
	if err != nil {
		return err
	}
	out, err := compress.Range(text, from, to)
	if err != nil {
		return err
	}
	if auditOn(root) {
		_, keep := compressOptions(f, root)
		compressstats.Record(root, keep, compressstats.Event{Kind: "recovery",
			// Claude Code gives its tool processes the session id the hooks see; other hosts leave it empty.
			Session:  compressstats.SessionID(os.Getenv("CLAUDE_CODE_SESSION_ID")),
			Artifact: filepath.Base(f.args[0]), Lines: strings.Count(out, "\n"), BytesOut: len(out)})
	}
	_, err = io.WriteString(stdout, out)
	return err
}

// configCompress reads or sets compress.lines | bytes | line_bytes | keep_days
// in the global config. 0 restores the default.
func configCompress(args []string, g *store.GlobalConfig, storeRoot string, stdout io.Writer) error {
	if g.Compress == nil {
		g.Compress = &store.CompressConfig{}
	}
	return configCompressIn(args, g.Compress, func() error { return store.SaveGlobalConfig(storeRoot, g) }, func(s string) string { return s }, stdout)
}

// configCompressIn is configCompress on any CompressConfig (global or a
// project's); save persists it and label spells the key in the echo.
func configCompressIn(args []string, c *store.CompressConfig, save func() error, label func(string) string, stdout io.Writer) error {
	if len(args) > 0 && strings.HasPrefix(args[0], "compress.smart.") {
		return configSmartIn(args, c, save, label, stdout)
	}
	fields := map[string]*int{
		"compress.lines": &c.Lines, "compress.bytes": &c.Bytes,
		"compress.line_bytes": &c.LineBytes, "compress.max_lines": &c.MaxLines, "compress.keep_days": &c.KeepDays, "compress.max_store_mb": &c.MaxStoreMB,
		"compress.image_max_edge": &c.ImageMaxEdge,
	}
	fields["compress.image_ocr_timeout_ms"] = &c.ImageOCRTimeoutMS
	fields["compress.image_small_floor"] = &c.ImageSmallFloor
	fields["compress.shunt_lines"] = &c.ShuntLines
	fields["compress.shunt_bytes"] = &c.ShuntBytes
	if sp := imageStringField(c, args[0]); sp != nil {
		return configImageString(args, c, sp, save, label, stdout)
	}
	if args[0] == "compress.shunt_mode" {
		return configImageString(args, c, &c.ShuntMode, save, label, stdout)
	}
	p, ok := fields[args[0]]
	if !ok {
		return fmt.Errorf("unknown config key %q — compress keys: compress.lines, compress.bytes, compress.line_bytes, compress.max_lines, compress.keep_days, compress.max_store_mb, compress.image_max_edge, %s, compress.shunt_mode, compress.shunt_lines, compress.shunt_bytes", args[0], strings.Join(imageKeyNames(), ", "))
	}
	if len(args) == 1 {
		fmt.Fprintln(stdout, *p)
		return nil
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 0 {
		return fmt.Errorf("%s must be a whole number >= 0 (0 = default)", args[0])
	}
	*p = n
	if err := save(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s = %d\n", label(args[0]), n)
	return nil
}
