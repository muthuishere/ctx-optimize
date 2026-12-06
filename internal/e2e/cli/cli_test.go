package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
)

func runCLI(t *testing.T, x Extra, args ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := Run(args, &o, &e, x)
	return code, o.String(), e.String()
}

func TestUsageAndUnknownCommand(t *testing.T) {
	if code, out, _ := runCLI(t, Extra{Name: "x"}); code != 0 || !strings.Contains(out, "hosts") || !strings.Contains(out, "contract") {
		t.Fatalf("%d %q", code, out)
	}
	if code, _, errs := runCLI(t, Extra{Name: "x"}, "frobnicate"); code != 2 || !strings.Contains(errs, "unknown command") {
		t.Fatalf("%d %q", code, errs)
	}
}

func TestHostsJSONListsEveryAdapterAndClaimsNothingUnproven(t *testing.T) {
	code, out, _ := runCLI(t, Extra{}, "hosts", "--json")
	if code != 0 {
		t.Fatal(code)
	}
	var caps []host.Capability
	if err := json.Unmarshal([]byte(out), &caps); err != nil || len(caps) != len(host.All()) {
		t.Fatalf("%v %d", err, len(caps))
	}
	for _, c := range caps {
		if (c.Name == "devin" || c.Name == "agy" || c.Name == "grok") && c.Status == host.Verified {
			t.Errorf("%s claims verified", c.Name)
		}
	}
}

func TestRunRejectsBadInputWithExit2(t *testing.T) {
	x := Extra{Scenarios: fstest.MapFS{"a.json": {Data: []byte(`{"schema":"e2e.scenario/v1","name":"a","prompt":"p","script":{"steps":[{"text":"t"}]}}`)}}}
	for _, args := range [][]string{{"run", "nope"}, {"run", "--mode", "weird"}, {"run", "--host", "vim"}} {
		if code, _, _ := runCLI(t, x, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if code, out, _ := runCLI(t, x, "scenarios"); code != 0 || !strings.Contains(out, "a ") {
		t.Fatalf("%d %q", code, out)
	}
}

func TestSelectingOneScenarioRunsOnlyThatOne(t *testing.T) {
	mk := func(n string) []byte {
		return []byte(`{"schema":"e2e.scenario/v1","name":"` + n + `","prompt":"p","hosts":["devin"],"script":{"steps":[{"text":"t"}]}}`)
	}
	x := Extra{Scenarios: fstest.MapFS{"a.json": {Data: mk("a")}, "b.json": {Data: mk("b")}}}
	_, out, _ := runCLI(t, x, "run", "--host", "devin", "--json", "a")
	var rs []struct{ Scenario string }
	if err := json.Unmarshal([]byte(out), &rs); err != nil || len(rs) != 1 || rs[0].Scenario != "a" {
		t.Fatalf("%v %s", err, out)
	}
}

func TestTapeCheck(t *testing.T) {
	d := t.TempDir()
	good := filepath.Join(d, "g.jsonl")
	var buf bytes.Buffer
	(&tape.Tape{Header: tape.Header{Host: "claude", HostVersion: "1"}, Exchanges: []tape.Exchange{{Key: "k", Chunks: []tape.Chunk{{Data: "x"}}}}}).Write(&buf)
	os.WriteFile(good, buf.Bytes(), 0o644)
	if code, out, _ := runCLI(t, Extra{}, "tape", "check", good); code != 0 || !strings.Contains(out, "1 exchanges") {
		t.Fatalf("%d %q", code, out)
	}
	bad := filepath.Join(d, "b.jsonl")
	os.WriteFile(bad, []byte("not a tape\n"), 0o644)
	if code, _, _ := runCLI(t, Extra{}, "tape", "check", bad); code != 1 {
		t.Fatal(code)
	}
	leak := filepath.Join(d, "l.jsonl")
	os.WriteFile(leak, []byte(`{"kind":"header","schema":"e2e.tape/v1"}`+"\n"+`{"kind":"exchange","key":"k","chunks":[{"data":"sk-ant-api03-ABCDEFGHIJKLMNOPQRSTUV"}]}`+"\n"), 0o644)
	if code, _, errs := runCLI(t, Extra{}, "tape", "check", leak); code != 1 || !strings.Contains(errs, "credential") {
		t.Fatalf("%d %q", code, errs)
	}
}
