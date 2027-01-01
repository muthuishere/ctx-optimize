package app

import (
	"os"
	"path/filepath"
	"testing"
)

// A config points a module at another folder and then back: its graph follows.
func TestModuleFolderChangedAndBack(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	writeRepoAt(t, dir, map[string]string{"go.mod": "module r\n",
		"services/api/go.mod": "module api\n", "services/api/pay.go": "package api\n\nfunc Pay() int { return 1 }\n",
		"ev/go.mod": "module api\n", "ev/pay.go": "package api\n\nfunc PayOther() {}\n"})
	there, away := `{"name":"r","modules":[{"path":"services/api"}]}`, `{"name":"r","modules":[{"name":"services/api","paths":["ev"]}]}`
	os.MkdirAll(filepath.Join(dir, ".ctxoptimize"), 0o755)
	for i, cfg := range []string{there, away, there} {
		if err := os.WriteFile(filepath.Join(dir, ".ctxoptimize", "config.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		runCLI(t, 0, "add", "--path", dir)
		t.Logf("step %d", i)
		runCLI(t, 0, "card", "Pay", "--path", dir)
		runCLI(t, 0, "card", "PayOther", "--path", dir)
	}
}
