package compressstats

import "testing"

// `run` rows have their own section; image rows count when marked (a script's
// image read reaches the model), and unmarked ones are totalled apart.
func TestRunRowsAndImageOrigins(t *testing.T) {
	root := t.TempDir()
	Record(root, 7, Event{Kind: "decision", Host: "run", Session: "s", Outcome: "compressed", BytesIn: 900, BytesShown: 900, BytesOut: 90})
	for _, o := range []string{"direct", "script", ""} {
		Record(root, 7, Event{Kind: "image", Host: "claude", Origin: o, Reason: "shrunk", TokensBefore: 100, TokensAfter: 40})
	}
	s, err := Summarize(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Unmarked != nil || s.BytesSaved != 0 || s.Run == nil || s.Run.Commands != 1 {
		t.Fatalf("a run row is never saved and never unmarked: %+v", s)
	}
	Record(root, 7, Event{Kind: "decision", Host: "claude", Session: "s", Origin: "direct", Outcome: "passthrough"})
	if s, _ = Summarize(root, ""); len(s.Sessions) != 1 || s.Sessions[0].Host != "claude" {
		t.Fatalf("a session that also used run is named after its agent: %+v", s.Sessions)
	}
	if im := s.Images; im.TokensBefore != 200 || im.TokensSaved != 120 || im.Unmarked == nil || im.Unmarked.Count != 1 || im.Unmarked.TokensBefore != 100 {
		t.Fatalf("images: %+v %+v", im, im.Unmarked)
	}
}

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
