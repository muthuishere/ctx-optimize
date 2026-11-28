package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func imageEvents(t *testing.T, store string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(store, "compress.ndjson"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && m["kind"] == "image" {
			out = append(out, m)
		}
	}
	return out
}

func TestImageDecisionsAreRecordedAsNumbers(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	dir := t.TempDir()
	big := bigPNG(t, dir, "shot.png", 1920, 1080)
	small := bigPNG(t, dir, "small.png", 300, 200)
	gif := filepath.Join(dir, "a.gif")
	os.WriteFile(gif, []byte("GIF89a"), 0o644)
	bad := filepath.Join(dir, "bad.png")
	os.WriteFile(bad, []byte("not a png"), 0o644)
	for _, p := range []string{big, small, gif, bad} {
		runHook(t, preToolPayload("Read", "file_path", p, dir), "pre-tool")
	}
	runHook(t, preToolPayload("Read", "file_path", filepath.Join(dir, "x.txt"), dir), "pre-tool") // not an image: no row
	ev := imageEvents(t, store)
	if len(ev) != 4 {
		t.Fatalf("want 4 image rows, got %d: %v", len(ev), ev)
	}
	want := []struct {
		reason                 string
		fw, fh, tw, th, tb, ta float64
	}{{"shrunk", 1920, 1080, 1024, 576, 2691, 777}, {"small", 300, 200, 300, 200, 88, 88}, {"unsupported", 0, 0, 0, 0, 0, 0}, {"error", 0, 0, 0, 0, 0, 0}}
	for i, w := range want {
		g := ev[i]
		num := func(k string) float64 { v, _ := g[k].(float64); return v }
		if g["reason"] != w.reason || num("from_w") != w.fw || num("from_h") != w.fh || num("to_w") != w.tw || num("to_h") != w.th ||
			num("tokens_before") != w.tb || num("tokens_after") != w.ta {
			t.Errorf("row %d: %v want %+v", i, g, w)
		}
		for k := range g {
			if k == "path" || k == "file" || k == "command" {
				t.Errorf("row %d carries content-ish key %q", i, k)
			}
		}
	}
	rc, out, e := runWithStdin(t, "", "usage", "--compress", "--json")
	if rc != 0 {
		t.Fatal(e)
	}
	var s struct {
		Images struct {
			Count        int
			TokensBefore int `json:"tokens_before"`
			TokensAfter  int `json:"tokens_after"`
			Reasons      map[string]int
		}
	}
	if json.Unmarshal([]byte(out), &s) != nil || s.Images.Count != 4 || s.Images.TokensBefore != 2691+88 || s.Images.TokensAfter != 777+88 || s.Images.Reasons["shrunk"] != 1 {
		t.Fatalf("summary: %s", out)
	}
	_, txt, _ := runWithStdin(t, "", "usage", "--compress")
	if !strings.Contains(txt, "1920x1080 -> 1024x576") || !strings.Contains(txt, "tokens 2691 -> 777") {
		t.Fatalf("text view:\n%s", txt)
	}
}

func TestStatusListsShrunkImages(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	dir := t.TempDir()
	runHook(t, preToolPayload("Read", "file_path", bigPNG(t, dir, "shot.png", 1920, 1080), dir), "pre-tool")
	n, bytes := 0, int64(0)
	es, _ := os.ReadDir(filepath.Join(store, "artifacts", "images"))
	for _, e := range es {
		i, _ := e.Info()
		n++
		bytes += i.Size()
	}
	if n != 1 || bytes == 0 {
		t.Fatalf("copies: %d", n)
	}
}
