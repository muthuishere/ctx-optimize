package compressstats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommandHeadSkipsSecretsAndWrappers(t *testing.T) {
	cases := map[string]string{
		"make test":                                "make",
		"TOKEN=sup3rsecret make test":              "make",
		"env -i HOME=/x API_KEY=abc go test ./...": "go",
		"cd repo && npm run build | tee log":       "npm",
		"/usr/bin/git status":                      "git",
		"sudo -n apt-get install x":                "apt-get",
		"":                                         "",
		"echo 'a;b'":                               "echo",
	}
	for in, want := range cases {
		if got := CommandHead(in); got != want {
			t.Errorf("CommandHead(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("a", 80)
	if got := CommandHead(long); len(got) != maxCommand {
		t.Errorf("command head not capped: %d", len(got))
	}
	if got := CommandHead("rm\x00bad\"name"); strings.ContainsAny(got, "\x00\"") {
		t.Errorf("unsafe chars kept: %q", got)
	}
}

func TestCommandHeadNeverLeaksQuotedValues(t *testing.T) {
	for _, in := range []string{
		`GH_TOKEN="ghp_abc def" make test`,
		`"API_KEY=abc123" make`,
		`TOKEN='my secret' make`,
		`"my secret" make`,
	} {
		got := CommandHead(in)
		if got != "make" {
			t.Errorf("CommandHead(%q) = %q, want make (no value fragment)", in, got)
		}
	}
	for in, want := range map[string]string{
		`TOKEN=sk\ live make test`:  "make",
		`--password hunter2 make`:   "",
		`env -i FOO=1 go test`:      "go",
		`sudo -n apt-get install x`: "apt-get",
	} {
		if got := CommandHead(in); got != want {
			t.Errorf("CommandHead(%q) = %q, want %q", in, got, want)
		}
	}
	if got := CommandHead("/usr/bin/env -i FOO=1 go test"); got != "go" {
		t.Errorf("full-path wrapper not skipped: %q", got)
	}
}

func TestRecoveryAttributedToEverySessionThatProducedArtifact(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for _, s := range []string{"A", "B"} { // identical output: same artifact id
		Record(root, 7, Event{TS: now, Kind: "decision", Session: s, Outcome: "compressed", Reason: "compressed", BytesShown: 100, BytesOut: 10, Artifact: "same.txt"})
	}
	Record(root, 7, Event{TS: now, Kind: "recovery", Artifact: "same.txt", Lines: 1})
	a, _ := Summarize(root, "A")
	if a.Recoveries != 1 {
		t.Fatalf("session A must see the recovery of its own artifact: %+v", a)
	}
	none, _ := Summarize(root, "Z")
	if none.Recoveries != 0 {
		t.Fatalf("session Z produced nothing: %+v", none)
	}
}

func TestSessionIDSanitized(t *testing.T) {
	if got := SessionID("ab-12_x.y/../../etc"); strings.ContainsAny(got, "/ ") || got == "" {
		t.Errorf("SessionID kept unsafe chars: %q", got)
	}
}

func TestSummarizeTotalsAndAttribution(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	Record(root, 7, Event{TS: now, Kind: "decision", Host: "claude", Session: "s1", Command: "make",
		BytesIn: 1000, BytesShown: 1000, BytesOut: 200, Outcome: "compressed", Reason: "compressed", Artifact: "a1.txt"})
	Record(root, 7, Event{TS: now, Kind: "decision", Host: "devin", Session: "s2", Command: "go",
		BytesIn: 50, BytesShown: 50, BytesOut: 50, Outcome: "passthrough", Reason: "below-threshold"})
	Record(root, 7, Event{TS: now, Kind: "recovery", Artifact: "a1.txt", Lines: 3, BytesOut: 30})

	s, err := Summarize(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Decisions != 2 || s.Compressed != 1 || s.Passthrough != 1 || s.Recoveries != 1 {
		t.Fatalf("counts wrong: %+v", s)
	}
	if s.BytesSaved != 800 || s.EstTokensSaved != 200 || s.BytesShown != 1050 || s.BytesOut != 250 {
		t.Fatalf("bytes wrong: %+v", s)
	}
	if s.PassthroughWhy["below-threshold"] != 1 {
		t.Fatalf("passthrough reasons: %v", s.PassthroughWhy)
	}
	one, _ := Summarize(root, "s1")
	if one.Decisions != 1 || one.Recoveries != 1 || one.BytesSaved != 800 {
		t.Fatalf("session filter must keep s1 decisions and its recovery: %+v", one)
	}
}

func TestMissingFileIsZeroAndWritesNothing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	s, err := Summarize(root, "")
	if err != nil || s.Decisions != 0 {
		t.Fatalf("missing file: %v %+v", err, s)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("Summarize must not create the store directory")
	}
}

func TestPruneDropsOldEventsOnly(t *testing.T) {
	root := t.TempDir()
	Record(root, 7, Event{TS: time.Now().AddDate(0, 0, -30), Kind: "decision", Outcome: "passthrough", Reason: "old"})
	Record(root, 7, Event{TS: time.Now(), Kind: "decision", Outcome: "passthrough", Reason: "new"})
	Prune(root, 7)
	s, _ := Summarize(root, "")
	if s.Decisions != 1 || s.PassthroughWhy["new"] != 1 || s.PassthroughWhy["old"] != 0 {
		t.Fatalf("prune kept the wrong events: %+v", s.PassthroughWhy)
	}
}
