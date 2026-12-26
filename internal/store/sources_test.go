package store

import (
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/freshness"
)

// A store holds the graph of what was gathered last: another tree gathered
// into it before must not pass for unchanged.
func TestRecordSourceEndsOthers(t *testing.T) {
	s, err := Open(t.TempDir(), "r")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/a", "/a/b"} {
		if err := s.RecordSource(freshness.Source{Path: p, TreeSig: "sig" + p}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Sources()
	if len(got) != 2 || got[0].TreeSig != "" || got[1].TreeSig != "sig/a/b" {
		t.Errorf("%+v", got)
	}
}
