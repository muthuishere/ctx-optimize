package compressstats

import (
	"os"
	"testing"
	"time"
)

func TestOldRowsMoveToPartsAndSummarizeReadsThemAll(t *testing.T) {
	defer func(v int64) { partMax = v }(partMax)
	partMax = 2000
	root := t.TempDir()
	row := func(age time.Duration) {
		Record(root, 30, Event{TS: time.Now().Add(-age), Kind: "decision", Host: "claude", Session: "s", Origin: "direct",
			Outcome: "compressed", Artifact: "a.txt", BytesShown: 100, BytesOut: 10})
	}
	check := func(when string, want int) {
		t.Helper()
		s, err := Summarize(root, "")
		if err != nil || s.Decisions != want || s.BytesSaved != want*90 {
			t.Fatalf("%s: %+v, %v, want %d rows", when, s, err, want)
		}
	}
	for i := 0; i < 40; i++ {
		row(48 * time.Hour)
	}
	Prune(root, 30) // too big: rotated
	if _, err := os.Stat(Path(root)); !os.IsNotExist(err) {
		t.Fatalf("live file not rotated: %v", err)
	}
	row(0)
	check("rotated", 41)
	for _, p := range parts(root) { // let the part go quiet
		old := time.Now().Add(-time.Hour)
		_ = os.Chtimes(p, old, old)
	}
	Compact(root)
	if p := parts(root); len(p) < 2 {
		t.Fatalf("want gzipped chunks, got %v", p)
	}
	check("gzipped", 41)
	Prune(root, 1) // the chunks' newest rows are two days old
	if p := parts(root); len(p) != 0 {
		t.Fatalf("old parts left: %v", p)
	}
	check("pruned", 1)
}
