package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bigPNG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), uint8(x + y), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	os.WriteFile(p, b.Bytes(), 0o644)
	return p
}

func preToolPayload(tool, key, path, cwd string) string {
	b, _ := json.Marshal(map[string]any{"session_id": "s", "cwd": cwd, "hook_event_name": "PreToolUse", "tool_use_id": "toolu_test",
		"tool_name": tool, "tool_input": map[string]any{key: path, "offset": 1}})
	return string(b)
}

func updatedInput(t *testing.T, out string) map[string]any {
	t.Helper()
	var r struct {
		H struct {
			Event string         `json:"hookEventName"`
			In    map[string]any `json:"updatedInput"`
			Perm  string         `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.H.Event != "PreToolUse" {
		t.Fatalf("not a PreToolUse answer: %q (%v)", out, err)
	}
	if r.H.Perm != "" {
		t.Fatalf("the hook must never auto-approve, got permissionDecision=%q", r.H.Perm)
	}
	return r.H.In
}

func dimsOf(t *testing.T, p string) (int, int) {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, _, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	return c.Width, c.Height
}

func TestPreToolShrinksClaudeAndDevinReads(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	before, _ := os.ReadFile(img)
	cases := []struct{ tool, key, path, cwd string }{
		{"Read", "file_path", img, dir},
		{"read", "file_path", img, dir},
		{"view_image", "path", img, dir},
		{"Read", "file_path", "shot.png", dir}, // relative, resolved against cwd
	}
	for _, c := range cases {
		in := updatedInput(t, runHook(t, preToolPayload(c.tool, c.key, c.path, c.cwd), "pre-tool"))
		np, _ := in[c.key].(string)
		if !strings.HasPrefix(np, filepath.Join(store, "artifacts", "images")) {
			t.Fatalf("%s: path not rewritten into the store: %v", c.tool, in)
		}
		if w, h := dimsOf(t, np); w != 1024 || h != 576 {
			t.Errorf("%s: %dx%d", c.tool, w, h)
		}
		if in["offset"] != float64(1) {
			t.Errorf("other tool_input fields must be kept: %v", in)
		}
	}
	after, _ := os.ReadFile(img)
	if !bytes.Equal(before, after) {
		t.Fatal("the user's file must never change")
	}
}

func TestPreToolPassesEverythingElse(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	dir := t.TempDir()
	big := bigPNG(t, dir, "big.png", 1920, 1080)
	small := bigPNG(t, dir, "small.png", 800, 400)
	txt := filepath.Join(dir, "a.txt")
	os.WriteFile(txt, []byte("hi"), 0o644)
	for name, p := range map[string]string{
		"small image":     preToolPayload("Read", "file_path", small, dir),
		"text file":       preToolPayload("Read", "file_path", txt, dir),
		"other tool":      preToolPayload("Bash", "file_path", big, dir),
		"missing file":    preToolPayload("Read", "file_path", filepath.Join(dir, "no.png"), dir),
		"relative no cwd": preToolPayload("Read", "file_path", "big.png", ""),
		"tilde":           preToolPayload("Read", "file_path", "~/big.png", dir),
		"bad json":        "{nope",
		"empty":           "",
		"no tool_input":   `{"tool_name":"Read"}`,
	} {
		if out := runHook(t, p, "pre-tool"); out != "" {
			t.Errorf("%s: must be silent, got %q", name, out)
		}
	}
	if _, err := os.Stat(filepath.Join(store, "artifacts", "images")); err == nil {
		t.Error("pass-throughs must not create the images dir")
	}
}

func TestPreToolHonoursConfiguredEdge(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	if rc, _, e := runWithStdin(t, "", "config", "compress.image_max_edge", "640"); rc != 0 {
		t.Fatalf("config: %s", e)
	}
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	in := updatedInput(t, runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"))
	if w, h := dimsOf(t, in["file_path"].(string)); w != 640 || h != 360 {
		t.Fatalf("%dx%d", w, h)
	}
}

func TestImageShrinkVerb(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 2000, 1000)
	rc, out, e := runWithStdin(t, "", "image", "shrink", img, "--edge", "500")
	if rc != 0 {
		t.Fatalf("rc=%d %s", rc, e)
	}
	p := strings.TrimSpace(out)
	if w, h := dimsOf(t, p); w != 500 || h != 250 {
		t.Fatalf("%dx%d", w, h)
	}
	// already small: printed back unchanged
	_, out, _ = runWithStdin(t, "", "image", "shrink", p, "--edge", "500")
	if strings.TrimSpace(out) != p {
		t.Fatalf("small file must be printed back: %q", out)
	}
	_, out, _ = runWithStdin(t, "", "image", "shrink", img, "--json")
	var j map[string]any
	if json.Unmarshal([]byte(out), &j) != nil || j["changed"] != true || j["from"] != "2000x1000" || j["to"] != "1024x512" {
		t.Fatalf("json: %s", out)
	}
	if rc, _, _ := runWithStdin(t, "", "image", "shrink"); rc == 0 {
		t.Fatal("missing file argument must fail")
	}
	if rc, _, _ := runWithStdin(t, "", "image", "shrink", img, "--edge", "3"); rc == 0 {
		t.Fatal("tiny edge must be rejected")
	}
}
