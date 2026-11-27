package app

import "testing"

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
