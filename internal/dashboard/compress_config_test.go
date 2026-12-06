package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/store"
)

func putCompress(t *testing.T, base, tok, body string) string {
	t.Helper()
	resp, out := send(t, "PUT", base+"/api/input-compress", tok, body)
	if resp.StatusCode != 200 {
		t.Fatalf("PUT: %d %s", resp.StatusCode, out)
	}
	return out
}

// Saving the form exactly as it was loaded must not touch the config: no
// phantom defaults, no bool image_gray, no flat smart_* keys.
func TestInputCompressUnchangedSaveLeavesConfigByteIdentical(t *testing.T) {
	srv, root := testServer(t)
	tok := token(t, srv)
	cfg := filepath.Join(root, "config.json")
	cases := map[string]string{
		"no file":              "",
		"real shape":           "{\n  \"input_compression\": \"on\",\n  \"compress\": {\n    \"lines\": 10,\n    \"image_gray\": \"25\",\n    \"smart\": {\n      \"test_run\": false\n    }\n  }\n}\n",
		"hand-written compact": "{\"hooks\":\"claude\",\"compress\":{\"bytes\":4096}}",
	}
	for name, content := range cases {
		os.Remove(cfg)
		if content != "" {
			if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		loaded := string(get(t, srv.URL+"/api/input-compress", 200))
		putCompress(t, srv.URL, tok, loaded)
		got, err := os.ReadFile(cfg)
		if content == "" {
			if err == nil {
				t.Fatalf("%s: an unchanged save created config.json: %s", name, got)
			}
			continue
		}
		if string(got) != content {
			t.Fatalf("%s: unchanged save rewrote the config\nwant %q\ngot  %q", name, content, got)
		}
	}
}

func TestInputCompressLoadShowsCLIDefaults(t *testing.T) {
	srv, _ := testServer(t)
	var st inputCompressState
	if err := json.Unmarshal(get(t, srv.URL+"/api/input-compress", 200), &st); err != nil {
		t.Fatal(err)
	}
	if st.Lines != 25 || st.Bytes != 8192 || st.ImageMaxEdge != 1024 || st.ImageGray {
		t.Fatalf("form must show the CLI defaults, got %+v", st)
	}
}

// A change writes only that key, in the shape the CLI reads, and the CLI
// loader (what every hook uses) reads it back.
func TestInputCompressChangeWritesOnlyThatKeyInRealShape(t *testing.T) {
	srv, root := testServer(t)
	tok := token(t, srv)
	var st inputCompressState
	json.Unmarshal(get(t, srv.URL+"/api/input-compress", 200), &st)
	st.Lines = 40
	st.ImageGray = true
	st.SmartDiagnostics = false
	st.TextOn = true
	putCompress(t, srv.URL, tok, mustJSON(t, st))

	data, _ := os.ReadFile(filepath.Join(root, "config.json"))
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	comp := raw["compress"].(map[string]any)
	if len(comp) != 3 || comp["lines"] != float64(40) || comp["image_gray"] != "25,50" {
		t.Fatalf("compress block must hold only the changes: %s", data)
	}
	if sm := comp["smart"].(map[string]any); len(sm) != 1 || sm["diagnostics"] != false {
		t.Fatalf("smart must be nested and minimal: %s", data)
	}
	if raw["input_compression"] != "on" || len(raw) != 2 {
		t.Fatalf("only the toggled switch is written: %s", data)
	}
	g, err := store.LoadGlobalConfig(root)
	if err != nil || g.Compress.Lines != 40 || g.Compress.ImageGray != "25,50" || *g.Compress.Smart.Diagnostics {
		t.Fatalf("CLI loader must read what the dashboard wrote: %+v %v", g.Compress, err)
	}
	if strings.Contains(string(data), "1092") || strings.Contains(string(data), "smart_") {
		t.Fatalf("phantom keys written: %s", data)
	}
}

// A config an older dashboard already corrupted still loads, and the next save repairs it:
// the phantom lines/image_max_edge stop being live values, a flat smart_*=false moves to
// compress.smart.*, and a value the user did choose is kept.
func TestInputCompressRepairsCorruptedShape(t *testing.T) {
	srv, root := testServer(t)
	tok := token(t, srv)
	bad := `{"compress":{"lines":60,"bytes":4096,"image_max_edge":1092,"image_gray":false,"smart_test_run":false,"smart_diagnostics":true,"image_mode":"shrink"}}`
	os.WriteFile(filepath.Join(root, "config.json"), []byte(bad), 0o644)
	if _, err := store.LoadGlobalConfig(root); err != nil {
		t.Fatalf("corrupted shape must still load: %v", err)
	}
	var st inputCompressState
	json.Unmarshal(get(t, srv.URL+"/api/input-compress", 200), &st)
	putCompress(t, srv.URL, tok, mustJSON(t, st))
	data, _ := os.ReadFile(filepath.Join(root, "config.json"))
	s := string(data)
	if strings.Contains(s, "smart_") || strings.Contains(s, "image_gray") || strings.Contains(s, "\"lines\"") || strings.Contains(s, "1092") {
		t.Fatalf("repair must drop the flat keys and the invented values: %s", s)
	}
	g, err := store.LoadGlobalConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if g.Compress.Smart == nil || g.Compress.Smart.TestRun == nil || *g.Compress.Smart.TestRun || g.Compress.Smart.Diagnostics != nil {
		t.Fatalf("smart_test_run:false must move to smart.test_run (and true be dropped): %+v", g.Compress.Smart)
	}
	if g.Compress.Bytes != 4096 {
		t.Fatalf("a value the user could have chosen is kept: %+v", g.Compress)
	}
	// Re-saving the repaired form changes nothing.
	json.Unmarshal(get(t, srv.URL+"/api/input-compress", 200), &st)
	if st.Lines != 25 || st.ImageMaxEdge != 1024 || st.SmartTestRun {
		t.Fatalf("form after repair: %+v", st)
	}
	putCompress(t, srv.URL, tok, mustJSON(t, st))
	if after, _ := os.ReadFile(filepath.Join(root, "config.json")); string(after) != s {
		t.Fatalf("second save changed the repaired file:\n%s\n%s", s, after)
	}
}

// Grayscale off then on restores the user's own menu instead of replacing it with the default.
func TestInputCompressGrayToggleRestoresCustomMenu(t *testing.T) {
	srv, root := testServer(t)
	tok := token(t, srv)
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"compress":{"image_gray":"30"}}`), 0o644)
	var st inputCompressState
	json.Unmarshal(get(t, srv.URL+"/api/input-compress", 200), &st)
	st.ImageGray = false
	putCompress(t, srv.URL, tok, mustJSON(t, st))
	if g, _ := store.LoadGlobalConfig(root); g.Compress != nil && g.Compress.ImageGray != "" {
		t.Fatalf("off must clear the CLI value: %+v", g.Compress)
	}
	st.ImageGray = true
	putCompress(t, srv.URL, tok, mustJSON(t, st))
	g, _ := store.LoadGlobalConfig(root)
	if g.Compress.ImageGray != "30" {
		t.Fatalf("on must restore the custom menu, got %q", g.Compress.ImageGray)
	}
	data, _ := os.ReadFile(filepath.Join(root, "config.json"))
	if strings.Contains(string(data), "image_gray_off") {
		t.Fatalf("stash left behind: %s", data)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
