package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAliasEligible(t *testing.T) {
	for exe, want := range map[string]bool{
		"/usr/local/bin/ctx-optimize": true,
		"C:/tools/ctx-optimize.exe":   true,
		"/tmp/go-build123/app.test":   false,
		"/usr/local/lib/node_modules/@muthuishere/ctx-optimize-darwin-arm64/bin/ctx-optimize": false,
	} {
		if got := aliasEligible(exe); got != want {
			t.Errorf("%s: got %v want %v", exe, got, want)
		}
	}
}

func TestDirOnPath(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if !dirOnPath(b, a+string(os.PathListSeparator)+b) {
		t.Error("b is on PATH")
	}
	if dirOnPath(b, a) {
		t.Error("b is not on PATH")
	}
}

// The npm wrapper must keep shipping ctxo on the same launcher.
func TestNpmDeclaresCtxoBin(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "npm", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct{ Bin map[string]string }
	if err := json.Unmarshal(b, &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Bin["ctxo"] == "" || pkg.Bin["ctxo"] != pkg.Bin["ctx-optimize"] {
		t.Fatalf("ctxo bin must point at the ctx-optimize launcher: %v", pkg.Bin)
	}
}
