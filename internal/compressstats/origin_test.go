package compressstats

import "testing"

// Only what a model read directly is "saved", less what it read back (ADR 2026-12-22).
func TestSavedCountsDirectRowsMinusReadBack(t *testing.T) {
	root := t.TempDir()
	dec := func(sess, origin, art string, shown, out int) {
		o := "passthrough"
		if art != "" {
			o = "compressed"
		}
		Record(root, 7, Event{Kind: "decision", Host: "claude", Session: sess, Origin: origin, Command: "make",
			Outcome: o, Reason: o, BytesShown: shown, BytesOut: out, Artifact: art})
	}
	rec := func(sess, art string, n int) {
		Record(root, 7, Event{Kind: "recovery", Session: sess, Artifact: art, BytesOut: n})
	}
	dec("s1", "direct", "a.txt", 1000, 100)
	dec("s1", "script", "", 5000, 5000)
	dec("s2", "", "old.txt", 800, 80) // an older row
	rec("s1", "a.txt", 1200)
	rec("s2", "old.txt", 50) // reading an older artifact back is not charged to the new figure

	s, err := Summarize(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if s.BytesGross != 900 || s.BytesReadBack != 1200 || s.BytesSaved != -300 || s.EstTokensSaved != -75 || s.BytesShown != 1000 || s.ScriptInternal != 1 {
		t.Fatalf("totals: %+v", s)
	}
	if u := s.Unmarked; u == nil || u.Decisions != 1 || u.Compressed != 1 || u.BytesCut != 720 {
		t.Fatalf("older rows are shown apart: %+v", s.Unmarked)
	}
	if len(s.TopCommands) != 1 || s.TopCommands[0].BytesSaved != 900 {
		t.Fatalf("top commands count direct rows only: %+v", s.TopCommands)
	}
	one, _ := Summarize(root, "s1")
	if one.GrossOnly || one.BytesSaved != -300 || one.Sessions[0].BytesSaved != -300 || one.Recoveries != 1 {
		t.Fatalf("a session with marked recoveries is net: %+v", one)
	}

	rec("", "a.txt", 10) // a host that gives no session
	all, _ := Summarize(root, "")
	if all.GrossOnly || all.BytesSaved != -310 {
		t.Fatalf("the total still subtracts it: %+v", all)
	}
	one, _ = Summarize(root, "s1")
	if !one.GrossOnly || one.BytesSaved != -300 || one.BytesReadBack != 1200 || !one.Sessions[0].GrossOnly || one.Sessions[0].BytesSaved != -300 {
		t.Fatalf("the session keeps the read-back it can attribute, and says one is missing: %+v", one)
	}
}
