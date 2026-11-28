package compress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func oneLineJSON(n int) string {
	var b strings.Builder
	b.WriteString(`{"z_first":1,"items":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":%d,"name":"n%d","deep":{"a":{"b":{"c":1}}}}`, i, i)
	}
	b.WriteString(`],"meta":{"page":1,"tags":["x","y"]}}`)
	return b.String()
}

func TestJSONPreviewOutlineSamplesAndPrettySidecar(t *testing.T) {
	root := t.TempDir()
	doc := oneLineJSON(2000)
	d := Decide(root, Input{Text: doc}, Options{}, 0)
	if !d.Changed {
		t.Fatalf("not compressed: %s", d.Reason)
	}
	for _, want := range []string{"JSON object, 3 keys", "z_first: number", "items: array[2000] of object{id, name, deep}",
		"meta.tags: array[2] of string", "items[0] {", "items[2] {", "Pretty copy"} {
		if !strings.Contains(d.Out, want) {
			t.Errorf("preview lacks %q:\n%s", want, d.Out)
		}
	}
	if strings.Contains(d.Out, "items[3]") {
		t.Error("only the first 3 items are sampled")
	}
	pretty := PrettyPathFor(root, doc)
	pb, err := os.ReadFile(pretty)
	if err != nil {
		t.Fatal(err)
	}
	// keys keep their original order (z_first before items before meta) and no byte of any value changes
	if !bytes.Contains(pb, []byte("\n  \"z_first\": 1,\n  \"items\": [")) {
		t.Errorf("pretty copy reordered keys: %.120s", pb)
	}
	var a, b2 any
	json.Unmarshal([]byte(doc), &a)
	json.Unmarshal(pb, &b2)
	if fmt.Sprint(a) != fmt.Sprint(b2) {
		t.Error("pretty copy is not the same document")
	}
	if orig, _ := os.ReadFile(PathFor(root, doc)); string(orig) != doc {
		t.Error("the original bytes must be kept untouched")
	}
	mid, err := Open(root, pretty)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Range(mid, 5000, 5002); err != nil || strings.Count(r, "\n") != 3 {
		t.Fatalf("read-lines in the middle: %q %v", r, err)
	}
	if d2 := Decide(root, Input{Text: doc}, Options{}, 0); d2.Out != d.Out {
		t.Error("JSON preview must be deterministic")
	}
}

func TestJSONPreviewTopLevelArrayAndFallbacks(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < 900; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":%d,"v":"%s"}`, i, strings.Repeat("x", 10))
	}
	b.WriteString("]")
	d := Decide(root, Input{Text: b.String()}, Options{}, 0)
	if !d.Changed || !strings.Contains(d.Out, "JSON array, 900 items") || !strings.Contains(d.Out, "[0] {") {
		t.Fatalf("array: %s", d.Out)
	}
	// invalid JSON: generic line preview, no sidecar
	bad := strings.Repeat("{\"a\":1,", 3000)
	root2 := t.TempDir()
	d = Decide(root2, Input{Text: bad}, Options{}, 0)
	if _, err := os.Stat(PrettyPathFor(root2, bad)); err == nil || strings.Contains(d.Out, "JSON object") {
		t.Fatalf("invalid JSON must use the generic preview: %.200s", d.Out)
	}
	// already pretty-printed (many lines): the outline at original lines, no sidecar
	pretty := new(bytes.Buffer)
	json.Indent(pretty, []byte(oneLineJSON(500)), "", "  ")
	root3 := t.TempDir()
	d = Decide(root3, Input{Text: pretty.String()}, Options{}, 0)
	if _, err := os.Stat(PrettyPathFor(root3, pretty.String())); !d.Changed || !strings.Contains(d.Out, "L3 items: array[500]") || err == nil {
		t.Fatalf("multi-line JSON: %.300s", d.Out)
	}
}

// A failing command that prints one JSON line still tells the model it failed.
func TestJSONPreviewKeepsExitStatus(t *testing.T) {
	code := 7
	d := Decide(t.TempDir(), Input{Text: oneLineJSON(500), ExitCode: &code}, Options{}, 0)
	if !d.Changed || !strings.Contains(d.Out, "exit status: 7") {
		t.Fatalf("exit status lost in the JSON preview:\n%s", d.Out)
	}
}

func TestNoteIsCarriedByBothPreviewKinds(t *testing.T) {
	d := Decide(t.TempDir(), Input{Text: oneLineJSON(500), Note: "NOTE-X"}, Options{}, 0)
	g := Decide(t.TempDir(), Input{Text: strings.Repeat("row\nrow2 a\n", 900), Note: "NOTE-X"}, Options{}, 0)
	if !strings.Contains(d.Out, "NOTE-X") || !strings.Contains(g.Out, "NOTE-X") {
		t.Fatalf("note lost:\n%s\n%s", d.Out, g.Out)
	}
}

func age(t *testing.T, p string, ago time.Duration) {
	t.Helper()
	at := time.Now().Add(-ago)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

// compress.max_store_mb: oldest first, pretty sidecars included, never the files just written.
func TestArtifactCapRemovesOldestFirst(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root)
	os.MkdirAll(dir, 0o700)
	mb := strings.Repeat("a", 1<<20)
	var names []string
	for i, ext := range []string{"o1.txt", "o2.pretty.json", "o3.txt", "o4.txt"} {
		p := filepath.Join(dir, ext)
		os.WriteFile(p, []byte(mb), 0o600)
		age(t, p, time.Duration(4-i)*time.Hour) // o1 oldest
		names = append(names, p)
	}
	if n, by := Usage(root); n != 4 || by != 4<<20 {
		t.Fatalf("usage %d files %d bytes", n, by)
	}
	if _, err := SaveSidecar(root, "fresh output\n", "", 7, 3); err != nil { // cap 3 MB
		t.Fatal(err)
	}
	for i, p := range names {
		_, err := os.Stat(p)
		if gone := err != nil; gone != (i < 2) { // 4 MB + tiny > 3 MB: the two oldest go
			t.Errorf("%s: removed=%v", filepath.Base(p), gone)
		}
	}
	if _, err := os.Stat(PathFor(root, "fresh output\n")); err != nil {
		t.Error("the artifact just written must survive the cap")
	}
}

// An original and its pretty sidecar are evicted together, and a file touched in the last minute stays.
func TestArtifactCapEvictsPairsTogetherAndSparesFresh(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root)
	os.MkdirAll(dir, 0o700)
	mb := strings.Repeat("a", 1<<20)
	for _, n := range []string{"aaaa.txt", "aaaa.pretty.json", "bbbb.txt", "cccc.txt"} {
		os.WriteFile(filepath.Join(dir, n), []byte(mb), 0o600)
	}
	age(t, filepath.Join(dir, "aaaa.txt"), 5*time.Hour)
	age(t, filepath.Join(dir, "aaaa.pretty.json"), 4*time.Hour) // slightly newer than its original
	age(t, filepath.Join(dir, "bbbb.txt"), 3*time.Hour)
	// cccc.txt was just written (a concurrent hook): untouchable
	if _, err := SaveSidecar(root, "x\n", "", 7, 2); err != nil { // cap 2 MB, 4 MB present
		t.Fatal(err)
	}
	for n, gone := range map[string]bool{"aaaa.txt": true, "aaaa.pretty.json": true, "bbbb.txt": true, "cccc.txt": false} {
		if _, err := os.Stat(filepath.Join(dir, n)); (err != nil) != gone {
			t.Errorf("%s: removed=%v want %v", n, err != nil, gone)
		}
	}
}

func TestArtifactCapAlsoAgesOutSidecarsAndRefusesOversizedResult(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root)
	os.MkdirAll(dir, 0o700)
	old := filepath.Join(dir, "x.pretty.json")
	os.WriteFile(old, []byte("{}"), 0o600)
	age(t, old, 9*24*time.Hour)
	Save(root, "a\nb\n", 7)
	if _, err := os.Stat(old); err == nil {
		t.Error("an old sidecar must be pruned by keep_days")
	}
	big := strings.Repeat("line of text here\n", 100000) // 1.8 MB > a 1 MB cap
	d := Decide(root, Input{Text: big}, Options{MaxStoreMB: 1}, 0)
	if d.Changed || d.Reason != "over-cap" {
		t.Fatalf("a result larger than the whole cap is not stored: %+v", d.Reason)
	}
}
