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
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// compressOptions resolves the machine-wide tuning (global config), then lets
// flags override it for one call.
func compressOptions(f *flags, storeRoot string) (compress.Options, int) {
	var o compress.Options
	keep := 0
	if g, err := store.LoadGlobalConfig(storeRoot); err == nil && g.Compress != nil {
		o = compress.Options{Lines: g.Compress.Lines, Bytes: g.Compress.Bytes, LineBytes: g.Compress.LineBytes, MaxLines: g.Compress.MaxLines, MaxStoreMB: g.Compress.MaxStoreMB, Off: smartOff(g.Compress.Smart)}
		keep = g.Compress.KeepDays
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
	_, keep := compressOptions(f, root)
	compressstats.Record(root, keep, compressstats.Event{Kind: "recovery",
		Artifact: filepath.Base(f.args[0]), Lines: strings.Count(out, "\n"), BytesOut: len(out)})
	_, err = io.WriteString(stdout, out)
	return err
}

// configCompress reads or sets compress.lines | bytes | line_bytes | keep_days
// in the global config. 0 restores the default.
func configCompress(args []string, g *store.GlobalConfig, storeRoot string, stdout io.Writer) error {
	if g.Compress == nil {
		g.Compress = &store.CompressConfig{}
	}
	if len(args) > 0 && strings.HasPrefix(args[0], "compress.smart.") {
		return configSmart(args, g, storeRoot, stdout)
	}
	fields := map[string]*int{
		"compress.lines": &g.Compress.Lines, "compress.bytes": &g.Compress.Bytes,
		"compress.line_bytes": &g.Compress.LineBytes, "compress.max_lines": &g.Compress.MaxLines, "compress.keep_days": &g.Compress.KeepDays, "compress.max_store_mb": &g.Compress.MaxStoreMB,
		"compress.image_max_edge": &g.Compress.ImageMaxEdge,
	}
	p, ok := fields[args[0]]
	if !ok {
		return fmt.Errorf("unknown config key %q — compress keys: compress.lines, compress.bytes, compress.line_bytes, compress.max_lines, compress.keep_days, compress.max_store_mb, compress.image_max_edge", args[0])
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
	if err := store.SaveGlobalConfig(storeRoot, g); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s = %d\n", args[0], n)
	return nil
}
