package app

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/compress"
)

func TestCompressDelegateStatusKeepsFieldsShrinksText(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("worker line with some detail\n", 400)
	raw, _ := json.Marshal(map[string]any{"state": "done", "session": "w-0123abcd", "changed_paths": []string{"a.go"}, "text": big})
	out := compressDelegateStatus(root, string(raw)+"\n", compress.Options{}, 0)
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	if m["state"] != "done" || m["session"] != "w-0123abcd" {
		t.Fatalf("status fields lost: %v", m)
	}
	if a, _ := m["text_artifact"].(string); a != "" {
		if got, err := os.ReadFile(a); err != nil || string(got) != big {
			t.Fatalf("artifact does not hold the original text: %v", err)
		}
	}
	if len(out) >= len(raw) || m["text_artifact"] == "" || m["text_artifact"] == nil {
		t.Fatalf("not compressed (%d vs %d): %v", len(out), len(raw), m["text_artifact"])
	}
}

func TestCompressDelegateStatusPassthrough(t *testing.T) {
	root := t.TempDir()
	for _, in := range []string{"not json", `{"state":"done","text":"short"}` + "\n", `{"state":"failed"}`} {
		if got := compressDelegateStatus(root, in, compress.Options{}, 0); got != in {
			t.Fatalf("changed %q -> %q", in, got)
		}
	}
}
