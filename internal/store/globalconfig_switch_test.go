package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadGlobalConfigAcceptsJSONBooleanSwitches(t *testing.T) {
	root := t.TempDir()
	body := `{"instructions":"CLAUDE","input_compression": false, "image_compression": true, "all": "off"}`
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadGlobalConfig(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.InputCompression != "off" || c.ImageCompression != "on" || c.All != "off" || c.Instructions != "CLAUDE" {
		t.Fatalf("got %+v", c)
	}
	if err := SaveGlobalConfig(root, c); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(filepath.Join(root, "config.json"))
	s := string(out)
	for _, want := range []string{`"input_compression": "off"`, `"image_compression": "on"`, `"all": "off"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("saved config lacks %s:\n%s", want, s)
		}
	}
}
