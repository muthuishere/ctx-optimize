package secretref

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const secret = "hunter2-do-not-print"

func pin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_GLOBAL_ENV", filepath.Join(dir, "global.env"))
	return dir
}

func TestValueFromEachSource(t *testing.T) {
	dir := pin(t)
	t.Setenv("REF_A", secret)
	os.WriteFile(filepath.Join(dir, "global.env"), []byte("REF_B="+secret+"\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "tok"), []byte(secret+"\n"), 0o600)
	for _, s := range []string{"${env:REF_A}", "${env:REF_B}", "${file:" + filepath.Join(dir, "tok") + "}"} {
		r, err := Parse(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if v, err := r.Value(); err != nil || v != secret {
			t.Errorf("%s: wrong value (err %v)", s, err)
		}
		if r.String() != s {
			t.Errorf("%s printed as %s", s, r)
		}
	}
}

func TestBadReferencesNeverEchoTheText(t *testing.T) {
	pin(t)
	for _, s := range []string{secret, "", "$" + secret, "${" + secret + "}", "${" + secret + ":x}",
		"${env:" + secret + "}", "${env:}", "${env:A", "x${env:A}", "${sec:-x " + secret + "}", "${sec:A,B}"} {
		_, err := Parse(s)
		if err == nil {
			t.Errorf("%q was accepted", s)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("the error repeats the text: %v", err)
		}
	}
}

func TestMissingOrEmptyIsAnError(t *testing.T) {
	dir := pin(t)
	empty := filepath.Join(dir, "empty")
	os.WriteFile(empty, []byte("\n"), 0o600)
	t.Setenv("REF_EMPTY", "")
	for _, r := range []Ref{{"env", "REF_EMPTY"}, {"env", "REF_NONE"}, {"file", empty}, {"file", empty + "x"}, {"sec", "NOPE"}} {
		if _, err := r.Value(); err == nil || !strings.Contains(err.Error(), r.String()) {
			t.Errorf("%s: want an error naming the reference, got %v", r, err)
		}
	}
}

// A stand-in for sec: `sec run NAME=VAR[,..] -- CMD ARGS`.
func TestSecRunsTheCommandWithTheValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	dir := pin(t)
	script := "#!/bin/sh\n[ \"$1\" = run ] || exit 9\nIFS=,\nfor p in $2; do export \"${p#*=}=" + secret + "\"; done\nunset IFS\nshift 3\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "sec"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	refs := []Ref{{"sec", "team@prod:TOKEN"}, {"sec", "OTHER"}, {"env", "X"}}
	cmd, err := SecCommand(refs, []string{os.Args[0], "-test.run=TestSecChild"})
	if err != nil || cmd == nil {
		t.Fatalf("no command: %v", err)
	}
	cmd.Env = append(cmd.Env, "SECRETREF_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if cmd, err := SecCommand([]Ref{{"env", "X"}}, nil); cmd != nil || err != nil {
		t.Error("env references must not start sec")
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := SecCommand(refs, nil); err == nil {
		t.Error("sec missing must be an error")
	}
}

func TestSecChild(t *testing.T) {
	if os.Getenv("SECRETREF_CHILD") == "" {
		t.Skip("run by TestSecRunsTheCommandWithTheValue")
	}
	refs := []Ref{{"sec", "team@prod:TOKEN"}, {"sec", "OTHER"}, {"sec", "MISSING"}}
	for _, r := range refs[:2] {
		if v, err := r.Value(); err != nil || v != secret {
			t.Errorf("%s not supplied: %v", r, err)
		}
	}
	if cmd, _ := SecCommand(refs, nil); cmd != nil {
		t.Error("would start sec again: a loop")
	}
	Forget()
	out, _ := exec.Command("env").Output()
	if strings.Contains(string(out), secret) {
		t.Error("a later program still sees the value")
	}
}
