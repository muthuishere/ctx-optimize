package switches

import (
	"path/filepath"
	"testing"
)

type cfgs struct{ global, project string }

func (c cfgs) load(t *testing.T) State {
	t.Helper()
	g, repo := t.TempDir(), t.TempDir()
	if c.global != "" {
		put(t, filepath.Join(g, "config.json"), c.global)
	}
	if c.project != "" {
		put(t, filepath.Join(repo, ".ctxoptimize", "config.json"), c.project)
	}
	return Load(g, repo)
}

// The ADR 2026-12-06-config-scope precedence table, one row per case.
func TestScopePrecedenceTable(t *testing.T) {
	rows := []struct {
		name   string
		c      cfgs
		key    string
		on     bool
		source string
		vetoed bool
	}{
		{"plain: project on beats global off", cfgs{`{"input_compression":"off"}`, `{"input_compression":"on"}`}, InputCompression, true, "project", false},
		{"plain: project off beats global on", cfgs{`{"input_compression":"on"}`, `{"input_compression":"off"}`}, InputCompression, false, "project", false},
		{"plain: unset project inherits global on", cfgs{`{"image_compression":"on"}`, `{}`}, ImageCompression, true, "global", false},
		{"global all=off beats a project key on", cfgs{`{"all":"off"}`, `{"input_compression":"on"}`}, InputCompression, false, "global", false},
		{"project all=off beats a project key on", cfgs{`{"input_compression":"on"}`, `{"all":"off","input_compression":"on"}`}, InputCompression, false, "project", false},
		{"all=on enables an unset plain key", cfgs{`{"all":"on"}`, `{}`}, ImageCompression, true, "global", false},
		{"explicit off beats all=on", cfgs{`{"all":"on"}`, `{"image_compression":"off"}`}, ImageCompression, false, "project", false},
		{"gated: global off vetoes project on (shunt)", cfgs{`{"compress":{"shunt_mode":"off"}}`, `{"compress":{"shunt_mode":"route"}}`}, Shunt, false, "global", true},
		{"gated: global off vetoes project on (audit)", cfgs{`{"compress_audit":"off"}`, `{"compress_audit":"on"}`}, CompressAudit, false, "global", true},
		{"gated: global off vetoes project on (delegation)", cfgs{`{"output_delegation":"off"}`, `{"output_delegation":"on"}`}, OutputDelegation, false, "global", true},
		{"gated: a project may NOT widen past an UNSET global", cfgs{`{}`, `{"compress_audit":"on"}`}, CompressAudit, false, "default", false},
		{"gated: project on, global explicitly on", cfgs{`{"compress_audit":"on"}`, `{"compress_audit":"on"}`}, CompressAudit, true, "project", false},
		{"plain: a project may still turn text compression on", cfgs{`{}`, `{"input_compression":"on"}`}, InputCompression, true, "project", false},
		{"gated: global on, project off narrows", cfgs{`{"compress":{"shunt_mode":"route"}}`, `{"compress":{"shunt_mode":"off"}}`}, Shunt, false, "project", false},
		{"gated: all=off stops shunt", cfgs{`{"all":"off","compress":{"shunt_mode":"route"}}`, `{}`}, Shunt, false, "global", false},
		{"all=on never turns shunt on", cfgs{`{"all":"on"}`, `{}`}, Shunt, false, "default", false},
		{"all=on never turns audit on", cfgs{`{"all":"on"}`, `{}`}, CompressAudit, false, "default", false},
		{"audit ignores all=off", cfgs{`{"all":"off","compress_audit":"on"}`, `{}`}, CompressAudit, true, "global", false},
		{"graph injection ships on", cfgs{`{}`, `{}`}, GraphInjection, true, "default", false},
		{"graph injection: project off", cfgs{`{}`, `{"graph_injection":"off"}`}, GraphInjection, false, "project", false},
		{"graph injection: global off, project on", cfgs{`{"graph_injection":"off"}`, `{"graph_injection":"on"}`}, GraphInjection, true, "project", false},
		{"graph injection ignores all=off", cfgs{`{"all":"off"}`, `{}`}, GraphInjection, true, "default", false},
		{"graph injection obeys its own off under all=off", cfgs{`{"all":"off","graph_injection":"off"}`, `{}`}, GraphInjection, false, "global", false},
		{"shunt: a JSON bool in a switch key still reads", cfgs{`{"compress_audit":false}`, `{"compress_audit":true}`}, CompressAudit, false, "global", true},
	}
	for _, r := range rows {
		got := r.c.load(t).Effective(r.key)
		if got.On != r.on || got.Source != r.source || got.Vetoes != r.vetoed {
			t.Errorf("%s: %+v, want on=%v source=%s vetoed=%v", r.name, got, r.on, r.source, r.vetoed)
		}
	}
}

// A project may switch on shunt routing, audit and output delegation only when the global
// explicitly says on (Muthu's decision, 2026-12-06: no trust system, the machine decides).
func TestProjectCannotTurnOnRiskyKeysOverAnUnsetGlobal(t *testing.T) {
	proj := `{"compress_audit":"on","output_delegation":"on","compress":{"shunt_mode":"route"},"input_compression":"on"}`
	st := cfgs{`{}`, proj}.load(t)
	for _, k := range []string{CompressAudit, OutputDelegation, Shunt} {
		if st.Effective(k).On {
			t.Errorf("%s: a project turned it on over an unset global", k)
		}
		if !st.IgnoredProject(k) || st.IgnoredNote(k) == "" {
			t.Errorf("%s: the ignore must be reported", k)
		}
		if st.ProjectRaw.Get(k) != "on" {
			t.Errorf("%s: ProjectRaw must still say what the file holds", k)
		}
		if w := st.Unreachable(k, true); !contains(w, "global") {
			t.Errorf("%s: unreachable text must say the global decides: %q", k, w)
		}
	}
	if !st.Effective(InputCompression).On {
		t.Error("text compression stays project-settable")
	}
	// A global explicit on makes the project's on harmless, not ignored.
	on := cfgs{`{"compress_audit":"on","output_delegation":"on","compress":{"shunt_mode":"route"}}`, proj}.load(t)
	for _, k := range []string{CompressAudit, OutputDelegation, Shunt} {
		if !on.Effective(k).On || on.IgnoredProject(k) {
			t.Errorf("%s: global on + project on must be on and not reported", k)
		}
	}
	// A global explicit off is still the veto, not the ignore.
	off := cfgs{`{"compress_audit":"off"}`, proj}.load(t)
	if r := off.Effective(CompressAudit); r.On || !r.Vetoes {
		t.Errorf("global off must veto: %+v", r)
	}
}

func TestUnreachableExplainsWhyASetValueDoesNotTakeEffect(t *testing.T) {
	st := cfgs{`{"all":"off"}`, `{"input_compression":"on"}`}.load(t)
	if w := st.Unreachable(InputCompression, true); w == "" {
		t.Fatal("all=off over a project on must be explained")
	}
	st = cfgs{`{"compress_audit":"off"}`, `{"compress_audit":"on"}`}.load(t)
	if w := st.Unreachable(CompressAudit, true); w == "" || !contains(w, "machine veto") {
		t.Fatalf("veto not explained: %q", w)
	}
	st = cfgs{`{}`, `{"input_compression":"on"}`}.load(t)
	if w := st.Unreachable(InputCompression, true); w != "" {
		t.Fatalf("a value that takes effect must not warn: %q", w)
	}
}

func TestNormalizeOrUnset(t *testing.T) {
	for in, want := range map[string]string{"on": "on", "OFF": "off", "unset": "", "Inherit": "", "true": "on"} {
		if got, err := NormalizeOrUnset(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if _, err := NormalizeOrUnset("maybe"); err == nil {
		t.Error("maybe must be refused")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
