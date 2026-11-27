package compressstats

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Round-5 review cases: each must give "".
func TestCommandHeadRound5(t *testing.T) {
	for _, in := range []string{
		"= hunter2", "=x hunter2", "1FOO=x hunter2", "a.b=x hunter2", "a-b=c hunter2",
		"FOO=secret\vhunter2", "FOO=secret\fhunter2", "FOO=secret\rhunter2",
		"exec\vhunter2", "\vhunter2", "hunter2() { ls; }",
	} {
		if got := CommandHead(in); got != "" {
			t.Errorf("CommandHead(%q) = %q, want empty", in, got)
		}
	}
	if got := CommandHead("FOO+=x make"); got != "make" {
		t.Errorf("valid += assignment must be skipped: %q", got)
	}
}

func TestRecordNeverCreatesStoreRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	Record(root, 7, Event{TS: time.Now(), Kind: "decision", Outcome: "passthrough", Reason: "x"})
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("Record must not create the store root")
	}
}
