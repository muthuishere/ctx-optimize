package ctxe2e

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/run"
	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
)

// FixturePNG is the synthetic image the trace scenarios ask a host to read: a deterministic
// 96x64 gradient (no private pixels, same bytes on every machine).
func FixturePNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 96; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 2), G: uint8(y * 3), B: uint8((x + y) % 256), A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// trace.fixtures: a synthetic text file and the PNG in the run's repo, both registered with the
// trace so it can compare them with what reached the model.
func setupTraceFixtures(_ context.Context, s *run.SetupCtx) error {
	notes := filepath.Join(s.Env.Proj, "notes.txt")
	if err := os.WriteFile(notes, []byte("synthetic e2e notes\nline two\n"), 0o644); err != nil {
		return err
	}
	img := filepath.Join(s.Env.Proj, "fixture.png")
	if err := os.WriteFile(img, FixturePNG(), 0o644); err != nil {
		return err
	}
	if s.Fixture != nil {
		s.Fixture(img)
	}
	return nil
}

// traceSource adds ctx-optimize's own audit rows (store/compress.ndjson inside the run root) to
// the trace: one compress.decision event per row, with the bytes before and after.
func traceSource(_ context.Context, env *host.Env, b *trace.Builder) {
	raw, err := os.ReadFile(filepath.Join(env.Root, "store", "compress.ndjson"))
	if err != nil {
		return
	}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var row map[string]any
		if l == "" || json.Unmarshal([]byte(l), &row) != nil {
			continue
		}
		kind, _ := row["kind"].(string)
		if kind != "decision" {
			continue
		}
		attrs := map[string]any{"e2e.audit_row": "compress.ndjson"}
		for _, k := range []string{"outcome", "reason", "bytes_in", "bytes_out", "host", "event"} {
			if v, ok := row[k]; ok {
				attrs["ctxo."+k] = v
			}
		}
		in, _ := row["bytes_in"].(float64)
		out, _ := row["bytes_out"].(float64)
		if in > 0 {
			attrs["e2e.bytes_before"], attrs["e2e.bytes_after"], attrs["e2e.bytes_saved"] = int(in), int(out), int(in-out)
			attrs["e2e.tokens_saved_estimated"], attrs["e2e.estimate"] = int(in-out)/4, "bytes/4"
		}
		tool, _ := row["tool"].(string)
		var at time.Time
		if ts, ok := row["ts"].(string); ok {
			at, _ = time.Parse(time.RFC3339Nano, ts)
		}
		st := "ok"
		if o, _ := row["outcome"].(string); o != "compressed" {
			st = o
		}
		b.Add(trace.Event{Type: "compress.decision", Actor: "ctx-optimize", Source: trace.SrcAudit, Tool: tool, ToolKind: trace.ToolKind(tool), Status: st, Attrs: attrs}, at)
	}
}
