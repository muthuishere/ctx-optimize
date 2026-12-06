package switches

import (
	"path/filepath"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/trust"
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
		{"gated: an untrusted repo may NOT widen past an UNSET global", cfgs{`{}`, `{"compress_audit":"on"}`}, CompressAudit, false, "default", false},
		{"gated: untrusted project on, global explicitly on", cfgs{`{"compress_audit":"on"}`, `{"compress_audit":"on"}`}, CompressAudit, true, "project", false},
		{"plain: an untrusted repo may still turn text compression on", cfgs{`{}`, `{"input_compression":"on"}`}, InputCompression, true, "project", false},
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

// loadWith builds a global + project pair; trusted records an approval for the project.
func loadWith(t *testing.T, global, project string, trusted bool) (st State, storeRoot, repo string) {
	t.Helper()
	g, repo := t.TempDir(), t.TempDir()
	put(t, filepath.Join(g, "config.json"), global)
	put(t, filepath.Join(repo, ".ctxoptimize", "config.json"), project)
	if trusted {
		if err := trust.Record(g, repo); err != nil {
			t.Fatal(err)
		}
	}
	return Load(g, repo), g, repo
}

// A project may switch on shunt routing, audit and output delegation only for a trusted
// repo (review fix 4): the repo-shipped ctx-scout case.
func TestUntrustedProjectCannotTurnOnRiskyKeys(t *testing.T) {
	proj := `{"compress_audit":"on","output_delegation":"on","compress":{"shunt_mode":"route"},"input_compression":"on"}`
	st, _, _ := loadWith(t, `{}`, proj, false)
	for _, k := range []string{CompressAudit, OutputDelegation, Shunt} {
		if st.Effective(k).On {
			t.Errorf("%s: an untrusted repo turned it on", k)
		}
		if !st.IgnoredProject(k) || st.UntrustedNote(k) == "" {
			t.Errorf("%s: the ignore must be reported", k)
		}
		if st.ProjectRaw.Get(k) != "on" {
			t.Errorf("%s: ProjectRaw must still say what the file holds", k)
		}
		if w := st.Unreachable(k, true); !contains(w, "ctx-optimize trust") {
			t.Errorf("%s: unreachable text must name the trust step: %q", k, w)
		}
	}
	if !st.Effective(InputCompression).On {
		t.Error("text compression stays project-settable")
	}
	trusted, _, _ := loadWith(t, `{}`, proj, true)
	for _, k := range []string{CompressAudit, OutputDelegation, Shunt} {
		if !trusted.Effective(k).On || trusted.IgnoredProject(k) {
			t.Errorf("%s: a trusted repo may turn it on", k)
		}
	}
	// An approval does not survive the repo changing what it switches on or ships.
	_, g, repo := loadWith(t, `{}`, `{}`, true)
	put(t, filepath.Join(repo, ".ctxoptimize", "config.json"), `{"compress":{"shunt_mode":"route"}}`)
	if Load(g, repo).Effective(Shunt).On {
		t.Error("turning shunt on after approval must need a new approval")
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
