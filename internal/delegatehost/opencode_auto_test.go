package delegatehost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With no model chosen the workers must not silently inherit the lead's model: the user's
// small_model wins, else a small-named model of the main model's provider.
func TestOpenCodeWorkersGetACheaperModelByDefault(t *testing.T) {
	for name, tc := range map[string]struct{ settings, want string }{
		"small_model":                     {`{"model":"acme/big","small_model":"other/tiny"}`, "other/tiny"},
		"by name":                         {`{"model":"acme/big","agent":{"a":{"model":"acme/big-flash"}},"small_model":""}`, "acme/big-flash"},
		"other provider is not picked":    {`{"model":"acme/big","agent":{"a":{"model":"zed/x-flash"}}}`, ""},
		"fast variant is not picked":      {`{"model":"acme/big","agent":{"a":{"model":"acme/x-mini-fast"}}}`, ""},
		"word match only":                 {`{"model":"acme/gemini"}`, ""},
		"no main model":                   {`{}`, ""},
		"routed id stays with its vendor": {`{"model":"router/acme/big","agent":{"a":{"model":"router/zed/x-flash"},"b":{"model":"router/acme/big-flash"},"c":{"model":"router/acme/big-flash:tee"}}}`, "router/acme/big-flash"},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newOC(t)
			if err := os.MkdirAll(a.ConfigDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(a.settingsPath(), []byte(tc.settings), 0o644); err != nil {
				t.Fatal(err)
			}
			rep, err := a.Apply(a.DefaultConfig(), false)
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-scout.md"))
			if err != nil {
				t.Fatal(err)
			}
			if got := frontmatterValue(string(b), "model"); got != tc.want {
				t.Fatalf("model %q, want %q (%+v)", got, tc.want, rep.Actions)
			}
			if len(rep.Actions) == 0 || !strings.Contains(rep.Actions[0].Summary, "model") {
				t.Fatalf("the choice must be reported: %+v", rep.Actions)
			}
			again, err := a.Apply(a.DefaultConfig(), false)
			if err != nil || again.Changed {
				t.Fatalf("second apply must change nothing: %+v %v", again, err)
			}
		})
	}
}
