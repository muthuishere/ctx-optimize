package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A stray closing line before the block (an older copy that lost its opening
// line) must not block the update, and nothing outside the block may change.
func TestMarkedBlockAfterAStrayEndLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "CLAUDE.md")
	before := "mine\nold copy\n" + globalEnd + "\nalso mine\n"
	if err := os.WriteFile(p, []byte(before+globalBegin+"\nstale\n"+globalEnd+"\ntail\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w, err := EnsureGlobalPointer([]string{p}); err != nil || len(w) != 1 {
		t.Fatal(w, err)
	}
	b, _ := os.ReadFile(p)
	if s := string(b); s != before+strings.TrimSuffix(globalBlock(), "\n")+"\ntail\n" {
		t.Fatalf("%q", s)
	}
	if _, err := RemoveGlobalPointer([]string{p}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	if s := string(b); !strings.HasPrefix(s, strings.TrimSuffix(before, "\n")) || strings.Contains(s, globalBegin) || !strings.Contains(s, "tail") {
		t.Fatalf("%q", s)
	}
}

func TestMarkedBlockWithoutEndNamesTheFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "CLAUDE.md")
	body := "mine\n" + globalBegin + "\nno end\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := EnsureGlobalPointer([]string{p})
	if err == nil || !strings.Contains(err.Error(), p) {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != body {
		t.Fatal("file was changed")
	}
}
