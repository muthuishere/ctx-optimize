//go:build !windows

package store

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

// A write that fails (here: a file-size limit standing in for a full disk) must
// leave the old graph whole, never new nodes beside old edges. The limit lets
// the new node file through and stops the edge file.
func TestFailedWriteKeepsTheOldGraph(t *testing.T) {
	big := &schema.Batch{Producer: "p", Nodes: []schema.Node{{ID: "new", Label: "new", Kind: "function", FileType: "code", Source: "a.go"}}}
	for i := range 2000 {
		big.Edges = append(big.Edges, schema.Edge{Source: "new", Target: "t" + strings.Repeat("x", 40) + string(rune('a'+i%26)) + strings.Repeat("y", i%50), Relation: "calls", Confidence: schema.Extracted})
	}
	writers := map[string]func(*Store) error{
		"ReplaceAll": func(s *Store) error { _, err := s.ReplaceAll([]*schema.Batch{big}, true); return err },
		"Replace":    func(s *Store) error { _, _, err := s.Replace(big, true); return err },
		"Merge":      func(s *Store) error { _, _, err := s.Merge(big); return err },
	}
	if dir := os.Getenv("CTXO_FSIZE_DIR"); dir != "" { // the child: limited for life
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 32 << 10, Max: 32 << 10}); err != nil {
			t.Fatal(err)
		}
		err := writers[os.Getenv("CTXO_FSIZE_WRITER")](Handle(dir, "k"))
		if err == nil {
			t.Fatal("the write should have failed")
		}
		t.Log("write error:", err)
		return
	}
	for name := range writers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := Open(dir, "k")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.Replace(oneNode("old"), true); err != nil {
				t.Fatal(err)
			}
			before := graphBytes(t, s)
			cmd := exec.Command(os.Args[0], "-test.run=^TestFailedWriteKeepsTheOldGraph$", "-test.v")
			cmd.Env = append(os.Environ(), "CTXO_FSIZE_DIR="+dir, "CTXO_FSIZE_WRITER="+name)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("child: %v\n%s", err, out)
			}
			if strings.Contains(string(out), "panic") {
				t.Fatalf("panic:\n%s", out)
			}
			if !strings.Contains(string(out), "old graph") {
				t.Errorf("the error does not say the old graph is kept:\n%s", out)
			}
			if graphBytes(t, s) != before {
				t.Error("the graph changed although the write failed")
			}
			noTemps(t, s.Dir)
		})
	}
}
