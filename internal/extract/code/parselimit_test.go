package code

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseLimitMB(t *testing.T) {
	for _, c := range []struct {
		memory uint64
		want   int
	}{{0, 1024}, {64 << 30, 1024}, {4 << 30, 1024}, {2 << 30, 512}, {512 << 20, 128}, {1 << 20, 1}} {
		if got, err := parseLimitMB(c.memory); err != nil || got != c.want {
			t.Errorf("memory %d: %d, %v, want %d", c.memory, got, err, c.want)
		}
	}
	t.Setenv(LimitEnv, "7")
	if got, err := parseLimitMB(64 << 30); err != nil || got != 7 {
		t.Errorf("override: %d, %v", got, err)
	}
}

// A value that cannot be read stops the run, with either engine.
func TestBadParseLimitIsAnError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"", "0", "-1", "1GB", "1.5", "99999999"} {
		t.Setenv(LimitEnv, v)
		if _, err := Extract(root); err == nil {
			t.Errorf("%s=%q was accepted", LimitEnv, v)
		}
		if _, err := ParseSignature(); err == nil {
			t.Errorf("%s=%q has a signature", LimitEnv, v)
		}
	}
}
