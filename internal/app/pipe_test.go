package app

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// First run and the skill top-up act only on a terminal, which they can tell only from the *os.File itself:
// wrapping stdout before them silently switched both off for add, up, sync and init.
func TestFirstRunGetsTheUnwrappedStdout(t *testing.T) {
	old := firstRun
	t.Cleanup(func() { firstRun = old })
	var got io.Writer
	firstRun = func(_ string, stdout, _ io.Writer) { got = stdout }
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	repo := t.TempDir()
	for _, verb := range []string{"add", "up", "sync", "init"} {
		var out bytes.Buffer
		got = nil
		Run([]string{verb, "--path", repo}, &out, io.Discard)
		if got != io.Writer(&out) {
			t.Errorf("%s: first run got %T, want the caller's own writer", verb, got)
		}
	}
}

// The reader is gone before the first progress line: the gather must still write the store and exit 0.
func TestGatherSurvivesAClosedStdout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGPIPE is a unix signal")
	}
	piped := func(dir string, args ...string) error {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		defer w.Close()
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env, cmd.Dir, cmd.Stdout = append(os.Environ(), "CTXO_PIPE_HELPER=1"), dir, w
		return cmd.Run()
	}
	for _, verb := range [][]string{{"add", ".", "--path", "."}, {"up"}, {"init"}} {
		store, repo := t.TempDir(), t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", store)
		if err := os.WriteFile(filepath.Join(repo, "m.go"), []byte("package m\n\nfunc F() {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if verb[0] == "init" {
			verb = append(verb, "--path", repo)
		}
		err := piped(repo, verb...)
		found, _ := filepath.Glob(filepath.Join(store, "*", "graph", "nodes.ndjson"))
		if err != nil || (verb[0] != "init" && len(found) != 1) {
			t.Errorf("%v: err %v, stores %v", verb, err, found)
		}
		if verb[0] == "add" { // a read verb still ends on the closed pipe, as before
			if err := piped(repo, "card", "F", "--path", repo); err == nil {
				t.Error("card must not swallow a closed pipe")
			}
		}
	}
}
