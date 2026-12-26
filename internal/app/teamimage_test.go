package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/teamserver"
)

// A container starts with nothing but its environment.
func TestImageStartsWithoutConfig(t *testing.T) {
	ctx := context.Background()
	start := func(bucket bool) (*teamserver.Server, string, error) {
		root := t.TempDir()
		s, err := teamserver.New(ctx, teamserver.Options{Root: root, Data: blob.Dir(root), Bucket: bucket, Image: true, Cache: t.TempDir(), Ops: teamOps()}, io.Discard)
		return s, root, err
	}
	t.Setenv("PORT", "")
	os.Unsetenv("CTX_READ_TOKEN")
	os.Unsetenv("CTX_ADMIN_TOKEN")
	s, root, err := start(false)
	if err != nil || s.Listen() != "0.0.0.0:4747" {
		t.Fatal(s, err)
	}
	if fi, err := os.Stat(filepath.Join(root, "server.token")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error("no tokens made", err)
	}
	// Servers of one bucket need the same tokens, so none are made up.
	if _, _, err := start(true); err == nil || !strings.Contains(err.Error(), "CTX_READ_TOKEN") {
		t.Errorf("%v", err)
	}
	for _, bucket := range []bool{false, true} {
		t.Setenv("PORT", "8081")
		t.Setenv("CTX_READ_TOKEN", testRead)
		t.Setenv("CTX_ADMIN_TOKEN", "")
		if _, _, err := start(bucket); err == nil || !strings.Contains(err.Error(), "CTX_ADMIN_TOKEN") {
			t.Errorf("one token missing: %v", err)
		}
		t.Setenv("CTX_READ_TOKEN", testRead)
		t.Setenv("CTX_ADMIN_TOKEN", testAdmin)
		s, root, err := start(bucket)
		if err != nil || s.Listen() != "0.0.0.0:8081" {
			t.Fatal(s, err)
		}
		if _, err := os.Stat(filepath.Join(root, "server.token")); err == nil {
			t.Error("made tokens although there were some")
		}
		if os.Getenv("CTX_READ_TOKEN")+os.Getenv("CTX_ADMIN_TOKEN") != "" {
			t.Error("git would inherit the tokens")
		}
	}
}
