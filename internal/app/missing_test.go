package app

import (
	"fmt"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/analyze"
)

// A missing name answered from the name lists reads as from the whole graph.
func TestMissingNameMatchesFullLoad(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	writeRepoAt(t, dir, mono)
	runCLI(t, 0, "init", "--scan", "--yes", "--instructions", "NONE", "--path", dir)
	runCLI(t, 0, "add", "--path", dir)
	offered := 0
	for _, at := range []string{dir, dir + "/services/api", dir + "/services/worker"} {
		for _, name := range []string{"HandleChekout", "Chekout", "handleCheckouts", "RunPayrolJob", "SharedThin", "sharedThings()", "a.Shared", "Nope", "x", "Dep", "x::Payroll", "TestChekout", "helperAp", "services", "handler.g"} {
			for _, extra := range [][]string{nil, {"--root"}} {
				f := parseFlags(append([]string{name, "--path", at}, extra...))
				l, ok := locate(f)
				if !ok {
					t.Errorf("%s in %s: the graph was needed", name, at)
					continue
				}
				l.Close()
				if l.err == nil {
					continue
				}
				nodes, _, _, _, err := loadGraphScoped(parseFlags(append([]string{name, "--path", at}, extra...)))
				if err != nil {
					t.Fatal(err)
				}
				_, _, want := analyze.ResolveVia(nodes, name)
				if fmt.Sprintf("%#v", want) != fmt.Sprintf("%#v", l.err) || fmt.Sprint(want) != fmt.Sprint(l.err) {
					t.Errorf("%s in %s %v:\n%v\n---\n%v", name, at, extra, l.err, want)
				}
				if nf, ok := l.err.(*analyze.NotFoundError); ok && len(nf.Candidates) > 0 {
					offered++
				}
			}
		}
	}
	if offered < 20 {
		t.Errorf("only %d refusals with near names", offered)
	}
}
