package imgshrink

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeShot(t *testing.T, dir string, w, h int) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y * 3), 200, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "shot.png")
	os.WriteFile(p, b.Bytes(), 0o644)
	return p
}

func TestFullIsACopyAndNeverTouchesTheUsersFile(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	src := writeShot(t, dir, 400, 300)
	old := time.Now().Add(-90 * 24 * time.Hour)
	os.Chtimes(src, old, old)
	before, _ := os.Stat(src)
	s, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	full, err := s.Full(root, 7)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(src)
	b, _ := os.ReadFile(full)
	if !bytes.Equal(a, b) {
		t.Fatal("the full copy must hold the original bytes")
	}
	fs, _ := os.Stat(full)
	if os.SameFile(before, fs) {
		t.Fatal("the full copy must not be a hard link: reuse touches its mtime and the prune judges it by age")
	}
	if _, err := s.Full(root, 7); err != nil { // reuse refreshes OUR copy only
		t.Fatal(err)
	}
	after, _ := os.Stat(src)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("reusing the copy changed the user's file mtime")
	}
	// an old screenshot's copy is not pruned the moment it is made
	if _, err := s.Scaled(root, 112, 84, false, "v28", 7); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(full); err != nil {
		t.Fatalf("the copy of an old screenshot was pruned: %v", err)
	}
}

func TestScaledSizeGrayAndDeterminism(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	src := writeShot(t, dir, 560, 280)
	s, _ := Open(src)
	p1, err := s.Scaled(root, 280, 140, false, "v50", 7)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.Scaled(root, 280, 140, true, "v50g", 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		p    string
		gray bool
	}{{p1, false}, {g, true}} {
		f, _ := os.Open(c.p)
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil || img.Bounds().Dx() != 280 || img.Bounds().Dy() != 140 {
			t.Fatalf("%s: %v %v", c.p, img.Bounds(), err)
		}
		_, isGray := img.(*image.Gray)
		if isGray != c.gray {
			t.Errorf("%s gray=%v", c.p, isGray)
		}
	}
	root2 := t.TempDir()
	p2, _ := s.Scaled(root2, 280, 140, false, "v50", 7)
	a, _ := os.ReadFile(p1)
	b, _ := os.ReadFile(p2)
	if !bytes.Equal(a, b) {
		t.Fatal("the same input must give the same bytes")
	}
}

func TestInsideResolvesSymlinksAndRejectsOthers(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	in := filepath.Join(Dir(root), "a-v25.png")
	os.MkdirAll(Dir(root), 0o700)
	os.WriteFile(in, []byte("x"), 0o600)
	os.WriteFile(filepath.Join(other, "b.png"), []byte("x"), 0o600)
	link := filepath.Join(other, "link.png")
	if os.Symlink(in, link) != nil {
		t.Skip("no symlinks here")
	}
	toOther := filepath.Join(Dir(root), "evil.png") // a symlink inside the folder pointing outside
	os.Symlink(filepath.Join(other, "b.png"), toOther)
	if !Inside(root, in) || !Inside(root, link) {
		t.Error("a file in the folder, and a symlink to it, are inside")
	}
	if Inside(root, filepath.Join(other, "b.png")) || Inside(root, toOther) || Inside(root, root) || Inside(root, filepath.Join(Dir(root), "missing.png")) {
		t.Error("anything else is outside")
	}
}
