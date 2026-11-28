package compress

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Shrunk image copies count against max_store_mb and go oldest first, sparing
// anything under a minute old and the protected copy (ADR 2026-11-28-image-status).
func TestCapCountsAndEvictsImages(t *testing.T) {
	root := t.TempDir()
	img := filepath.Join(Dir(root), "images")
	if err := os.MkdirAll(img, 0o700); err != nil {
		t.Fatal(err)
	}
	mk := func(p string, mb int, age time.Duration) {
		if err := os.WriteFile(p, make([]byte, mb<<20), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		_ = os.Chtimes(p, at, at)
	}
	mk(filepath.Join(img, "old.png"), 1, 3*time.Hour)
	mk(filepath.Join(img, "mid.png"), 1, 2*time.Hour)
	mk(filepath.Join(img, "fresh.png"), 1, 10*time.Second) // under a minute: stays
	mk(filepath.Join(Dir(root), "aaaa.txt"), 1, time.Hour)
	Enforce(root, 7, 2, "images/mine.png") // cap 2 MB, 4 MB held
	if _, err := os.Stat(filepath.Join(img, "old.png")); err == nil {
		t.Error("the oldest image must be evicted first")
	}
	if _, err := os.Stat(filepath.Join(img, "mid.png")); err == nil {
		t.Error("the next oldest image must go while over the cap")
	}
	if _, err := os.Stat(filepath.Join(img, "fresh.png")); err != nil {
		t.Error("an image under 1 minute old must be spared")
	}
	if _, err := os.Stat(filepath.Join(Dir(root), "aaaa.txt")); err != nil {
		t.Error("the text artifact fits once the old images are gone and must stay")
	}
}
