package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/store"
)

// A pulled store must answer from its index. The index is tied to the graph
// file's size and time on the machine that wrote it, so a transported one is
// stale or absent, and until ADR 2026-12-26-query-server every lookup on a
// pulled store loaded the whole graph.
func TestPullBuildsTheIndexOfEveryStore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("transport script uses sh")
	}
	for _, verb := range [][]string{{"remote", "pull"}, {"up"}} {
		t.Run(verb[0], func(t *testing.T) {
			repo := fakeMonorepo(t)
			t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
			runCLI(t, 0, "init", "--scan", "--yes", "--path", repo)
			runCLI(t, 0, "add", "--path", repo)
			host := t.TempDir()
			declareScriptRemote(t, repo, host, filepath.Join(t.TempDir(), "env.log"))
			runCLI(t, 0, "remote", "push", "--path", repo)

			key := filepath.Base(repo)
			keys := []string{key, key + "/services/api"}
			// Another machine: other file times, and one store without any index.
			old := time.Now().Add(-time.Hour)
			for _, k := range keys {
				for _, f := range []string{"nodes.ndjson", "edges.ndjson"} {
					p := filepath.Join(host, filepath.FromSlash(k), "graph", f)
					if err := os.Chtimes(p, old, old); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := os.RemoveAll(filepath.Join(host, key, "services", "api", "graph", "index")); err != nil {
				t.Fatal(err)
			}

			root := t.TempDir()
			t.Setenv("CTX_OPTIMIZE_STORE", root)
			runCLI(t, 0, append(verb, "--path", repo)...)
			for _, k := range keys {
				if !store.Handle(root, k).IndexCurrent() {
					t.Errorf("%s: no current index after the pull", k)
				}
			}
		})
	}
}
