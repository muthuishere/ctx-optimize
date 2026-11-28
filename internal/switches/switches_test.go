package switches

import (
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAbsentIsOn(t *testing.T) {
	st := Load(t.TempDir(), t.TempDir())
	for _, k := range Keys {
		if r := st.Effective(k); !r.On || r.Source != "default" {
			t.Errorf("%s: %+v", k, r)
		}
	}
}

func TestEachKeyOffBlocksOnlyItself(t *testing.T) {
	for _, off := range []string{InputCompression, ImageCompression, OutputDelegation} {
		g := t.TempDir()
		put(t, filepath.Join(g, "config.json"), "{\""+off+"\": \"off\"}")
		st := Load(g, "")
		for _, k := range []string{InputCompression, ImageCompression, OutputDelegation} {
			if got := st.Effective(k).On; got == (k == off) {
				t.Errorf("%s off: %s on=%v", off, k, got)
			}
		}
	}
}

func TestAllOffWinsAndOnDoesNotRewrite(t *testing.T) {
	g := t.TempDir()
	put(t, filepath.Join(g, "config.json"), `{"all":"off","image_compression":"on"}`)
	st := Load(g, "")
	for _, k := range []string{InputCompression, ImageCompression, OutputDelegation} {
		r := st.Effective(k)
		if r.On || r.Key != All || r.Source != "global" {
			t.Errorf("%s: %+v", k, r)
		}
	}
	put(t, filepath.Join(g, "config.json"), `{"all":"on","image_compression":"off"}`)
	st = Load(g, "")
	if st.Effective(ImageCompression).On || !st.Effective(InputCompression).On {
		t.Error("all=on must not override a feature key that is off")
	}
}

func TestProjectOverridesGlobalBothWays(t *testing.T) {
	g, p := t.TempDir(), t.TempDir()
	sub := filepath.Join(p, "a", "b")
	os.MkdirAll(sub, 0o755)
	put(t, filepath.Join(g, "config.json"), `{"input_compression":"off","image_compression":"on"}`)
	put(t, filepath.Join(p, ".ctxoptimize", "config.json"), `{"input_compression":"on","image_compression":"off"}`)
	st := Load(g, sub) // found by walking up
	if r := st.Effective(InputCompression); !r.On || r.Source != "project" {
		t.Errorf("project on over global off: %+v", r)
	}
	if r := st.Effective(ImageCompression); r.On || r.Source != "project" {
		t.Errorf("project off over global on: %+v", r)
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{"on": "on", "TRUE": "on", "1": "on", "yes": "on", "off": "off", "False": "off", "0": "off", "no": "off"} {
		if got, err := Normalize(in); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	if _, err := Normalize("maybe"); err == nil {
		t.Error("maybe must fail")
	}
}
