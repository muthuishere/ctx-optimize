package switches

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAbsentIsOff(t *testing.T) {
	st := Load(t.TempDir(), t.TempDir())
	for _, k := range Keys {
		// Everything ships dark except the graph pointer, which was on before it was a switch.
		if r := st.Effective(k); r.On != (k == GraphInjection) || r.Source != "default" {
			t.Errorf("%s: %+v", k, r)
		}
	}
}

func TestEachKeyOnTurnsOnOnlyItself(t *testing.T) {
	for _, on := range []string{InputCompression, ImageCompression, OutputDelegation} {
		g := t.TempDir()
		put(t, filepath.Join(g, "config.json"), "{\""+on+"\": \"on\"}")
		st := Load(g, "")
		for _, k := range []string{InputCompression, ImageCompression, OutputDelegation} {
			if got := st.Effective(k).On; got != (k == on) {
				t.Errorf("%s on: %s on=%v", on, k, got)
			}
		}
	}
}

func TestAllOnTurnsOnUnsetKeysButExplicitOffWins(t *testing.T) {
	g := t.TempDir()
	put(t, filepath.Join(g, "config.json"), `{"all":"on","image_compression":"off"}`)
	st := Load(g, "")
	if r := st.Effective(InputCompression); !r.On || r.Key != All || r.Source != "global" {
		t.Errorf("all on must turn on an unset key: %+v", r)
	}
	if st.Effective(ImageCompression).On {
		t.Error("an explicit key off must beat all=on")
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

func TestHandEditedValuesNormalizeAndGarbageIsUnset(t *testing.T) {
	g := t.TempDir()
	put(t, filepath.Join(g, "config.json"), `{"all":"true","input_compression":"ON","image_compression":"Off","output_delegation":true}`)
	s := Load(g, "")
	if !s.Effective(InputCompression).On || !s.Effective(OutputDelegation).On {
		t.Error("true/ON must read as on")
	}
	if s.Effective(ImageCompression).On {
		t.Error("an explicit Off must beat all=true")
	}
	put(t, filepath.Join(g, "config.json"), `{"all":false,"input_compression":"on"}`)
	if s := Load(g, ""); s.Effective(InputCompression).On {
		t.Error("boolean false (all off) must win")
	}
	// garbage and wrong types are ignored for that key only
	put(t, filepath.Join(g, "config.json"), `{"all":"banana","input_compression":7,"image_compression":null,"output_delegation":"off","instructions":"ALL"}`)
	s = Load(g, "")
	if s.Effective(InputCompression).On || s.Effective(ImageCompression).On {
		t.Error("garbage must be unset (off by default)")
	}
	if s.Effective(OutputDelegation).On {
		t.Error("a valid sibling key must survive a garbage key")
	}
}

func TestProjectAllOffBeatsGlobalKeyOn(t *testing.T) {
	g, p := t.TempDir(), t.TempDir()
	put(t, filepath.Join(g, "config.json"), `{"input_compression":"on"}`)
	put(t, filepath.Join(p, ".ctxoptimize", "config.json"), `{"all":"off"}`)
	if r := Load(g, p).Effective(InputCompression); r.On || r.Key != All || r.Source != "project" {
		t.Errorf("%+v", r)
	}
}

func TestOffMessageNamesDefault(t *testing.T) {
	r := Load(t.TempDir(), "").Effective(InputCompression)
	if m := r.OffMessage("x"); !strings.Contains(m, "config input-compress text on") {
		t.Error(m)
	}
}
