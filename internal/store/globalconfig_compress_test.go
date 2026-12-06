package store

import (
	"os"
	"strings"
	"testing"
)

// An older dashboard wrote image_gray as a boolean; the strict decode then failed
// the whole config and every hook ignored every setting. It must load.
func TestLoadGlobalConfigToleratesBoolImageGray(t *testing.T) {
	cases := map[string]string{"false": "", "true": DefaultImageGray, `"50"`: "50", "7": "", "null": ""}
	for in, want := range cases {
		root := t.TempDir()
		body := `{"input_compression":"on","compress":{"lines":9,"image_gray":` + in + `,"smart_test_run":true}}`
		os.WriteFile(globalConfigPath(root), []byte(body), 0o644)
		c, err := LoadGlobalConfig(root)
		if err != nil {
			t.Fatalf("image_gray=%s: %v", in, err)
		}
		if c.Compress == nil || c.Compress.Lines != 9 || c.Compress.ImageGray != want || c.InputCompression != "on" {
			t.Fatalf("image_gray=%s: got %+v, want gray %q and the other settings kept", in, c.Compress, want)
		}
	}
}

func TestConfigWarningsNameTheCorruptedShape(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(globalConfigPath(root), []byte(`{"compress":{"image_gray":false,"smart_test_run":true}}`), 0o644)
	w := strings.Join(ConfigWarnings(root), "\n")
	if !strings.Contains(w, "image_gray") || !strings.Contains(w, "smart_test_run") {
		t.Fatalf("warnings: %q", w)
	}
	os.WriteFile(globalConfigPath(root), []byte(`{"compress":{"image_gray":"25","smart":{"test_run":false}}}`), 0o644)
	if w := ConfigWarnings(root); len(w) != 0 {
		t.Fatalf("a healthy config warns: %v", w)
	}
}

// A hand-written image_gray_off: true used to fail the whole config on every load and write.
func TestLoadGlobalConfigToleratesNonStringImageGrayOff(t *testing.T) {
	for _, in := range []string{"true", "false", "7", "null", `{"a":1}`} {
		root := t.TempDir()
		os.WriteFile(globalConfigPath(root), []byte(`{"compress":{"lines":9,"image_gray_off":`+in+`}}`), 0o644)
		c, err := LoadGlobalConfig(root)
		if err != nil {
			t.Fatalf("image_gray_off=%s: %v", in, err)
		}
		if c.Compress == nil || c.Compress.Lines != 9 || c.Compress.ImageGrayOff != "" {
			t.Fatalf("image_gray_off=%s: %+v", in, c.Compress)
		}
		if in != "null" && !strings.Contains(strings.Join(ConfigWarnings(root), "\n"), "image_gray_off") {
			t.Fatalf("image_gray_off=%s: no warning", in)
		}
	}
	root := t.TempDir()
	os.WriteFile(globalConfigPath(root), []byte(`{"compress":{"image_gray_off":"30,60"}}`), 0o644)
	if c, _ := LoadGlobalConfig(root); c.Compress.ImageGrayOff != "30,60" {
		t.Fatalf("a string stash must still load: %+v", c.Compress)
	}
}
