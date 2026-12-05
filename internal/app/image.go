package app

import (
	"fmt"
	"io"
	"path/filepath"
	"strconv"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/imgshrink"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// cmdImage is `image shrink <file> [--edge N]` (ADR 55): print the path of a
// copy whose long edge is at most N (default compress.image_max_edge, 1024). A
// file that is already small, not a PNG/JPEG or unreadable is printed back
// unchanged, so callers can use the output path unconditionally. The numbers go
// as one JSON object with --json (give the file first: `image shrink f.png --json`).
func cmdImage(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) == 2 && f.args[0] == "card" {
		return cmdImageCard(f, stdout)
	}
	if len(f.args) != 2 || f.args[0] != "shrink" {
		return fmt.Errorf("usage: image shrink <file> [--edge N] [--json] | image card <file> [--host claude|devin] [--json]")
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	edge := 0
	if s := f.strs["edge"]; s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 16 {
			return fmt.Errorf("--edge must be a whole number >= 16")
		}
		edge = n
	}
	edge, keep := imageOptions(root, edge)
	res := imgshrink.Shrink(root, f.args[1], edge, keep)
	if res.Changed {
		compress.Enforce(root, keep, storeCapMB(root), "images/"+filepath.Base(res.Path))
	}
	if f.bools["json"] || f.strs["json"] != "" {
		writeHookJSON(stdout, map[string]any{"path": res.Path, "changed": res.Changed, "reason": res.Reason,
			"from": fmt.Sprintf("%dx%d", res.FromW, res.FromH), "to": fmt.Sprintf("%dx%d", res.ToW, res.ToH),
			"bytes_in": res.BytesIn, "bytes_out": res.BytesOut, "edge": edge})
		return nil
	}
	_, err = fmt.Fprintln(stdout, res.Path)
	return err
}
