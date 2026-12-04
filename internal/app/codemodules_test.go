package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/clicodemode/codemode"
)

// The shipped modules (internal/app/js, imported as "ctx:<name>") are checked
// against the registered ops, documented, and each one is run against a real
// gathered store.

func TestCodeModulesCheckClean(t *testing.T) {
	e := codemode.NewEngine(codeRegistry())
	if d := e.CheckModules(); len(d) != 0 {
		t.Fatalf("modules must check clean, got %+v", d)
	}
}

func TestCodeModulesAreListedAndDocumented(t *testing.T) {
	rc, out, errb := runCode(t, "", "modules")
	if rc != 0 {
		t.Fatalf("rc=%d err=%s", rc, errb)
	}
	for _, m := range []string{"ctx:find", "ctx:edit", "ctx:impact", "ctx:orient"} {
		if !strings.Contains(out, m) {
			t.Errorf("`code modules` must list %s:\n%s", m, out)
		}
	}
	// Every export carries a /** doc */ (it is what describe and skill show).
	for _, m := range []string{"ctx:find", "ctx:edit", "ctx:impact", "ctx:orient", "ctx:safe"} {
		_, d, _ := runCode(t, "", "describe", m)
		for _, line := range strings.Split(d, "\n") {
			if strings.HasPrefix(line, "  export ") && !strings.Contains(line, ": ") {
				t.Errorf("%s: export without a doc: %q", m, line)
			}
		}
	}
}

// runModuleProg runs src against the fixture store and returns the parsed value.
func runModuleProg(t *testing.T, src string) map[string]json.RawMessage {
	t.Helper()
	rc, out, errb := runCode(t, "", "run", writeProg(t, src), "--json")
	if rc != 0 {
		t.Fatalf("rc=%d out=%s err=%s", rc, out, errb)
	}
	r := parseResult(t, out)
	if !r.OK {
		t.Fatalf("program failed: %s", out)
	}
	var v map[string]json.RawMessage
	if err := json.Unmarshal(r.Value, &v); err != nil {
		t.Fatalf("value is not an object: %s", r.Value)
	}
	return v
}

func TestCodeModuleFind(t *testing.T) {
	t.Chdir(codeFixture(t))
	v := runModuleProg(t, `import { findCards } from "ctx:find"
const cards = await findCards("Greet", 3);
({cards})`)
	var cards []struct{ Label, Signature string }
	if err := json.Unmarshal(v["cards"], &cards); err != nil || len(cards) == 0 {
		t.Fatalf("findCards returned nothing: %s", v["cards"])
	}
	found := false
	for _, c := range cards {
		if c.Label == "Greet" && strings.Contains(c.Signature, "func Greet") {
			found = true
		}
	}
	if !found {
		t.Errorf("Greet card missing: %s", v["cards"])
	}
}

// findCards must read the hits wherever ops.ctx.query puts them: a multi-module
// repo answers {scope, result: {hits}} from the module and the root scope
// (issue #53), a single repo answers {hits}. Run against real gathered stores.
func TestCodeModuleFindAcrossScopes(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	repo := fakeMonorepo(t)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	runCLI(t, 0, "init", "--scan", "--yes", "--path", repo)
	runCLI(t, 0, "add", "--path", repo)

	for _, c := range []struct{ name, dir, terms, want string }{
		{"module scope", filepath.Join(repo, "services", "api"), `"HandleCheckout"`, "HandleCheckout"},
		{"root scope", repo, `"RunPayrollJob"`, "RunPayrollJob"},
		{"module scope escalating to a sibling", filepath.Join(repo, "services", "api"), `"RunPayrollJob"`, "RunPayrollJob"},
		{"terms as an array", repo, `["HandleCheckout"]`, "HandleCheckout"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(c.dir)
			v := runModuleProg(t, `import { findCards } from "ctx:find"
const cards = await findCards(`+c.terms+`, 3);
({cards})`)
			var cards []struct{ Label, File string }
			if err := json.Unmarshal(v["cards"], &cards); err != nil || len(cards) == 0 {
				t.Fatalf("findCards returned nothing: %s", v["cards"])
			}
			found := false
			for _, card := range cards {
				found = found || card.Label == c.want
			}
			if !found {
				t.Errorf("%s card missing: %s", c.want, v["cards"])
			}
		})
	}
}

// Every other module helper, run in the multi-module scopes where the op
// envelopes differ (the #53 audit): each must return real data, not throw.
func TestCodeModulesAcrossScopes(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	repo := fakeMonorepo(t)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	runCLI(t, 0, "init", "--scan", "--yes", "--path", repo)
	runCLI(t, 0, "add", "--path", repo)

	for _, dir := range []string{repo, filepath.Join(repo, "services", "api")} {
		t.Run(strings.TrimPrefix(dir, repo)+"/", func(t *testing.T) {
			t.Chdir(dir)
			v := runModuleProg(t, `import { planEdit, planEdits } from "ctx:edit"
import { blastRadius } from "ctx:impact"
import { orient, connect } from "ctx:orient"
const one = await planEdit("HandleCheckout");
const many = await planEdits(["HandleCheckout", "RunPayrollJob", "NoSuchSymbol"]);
const blast = await blastRadius(["HandleCheckout", "RunPayrollJob"], 2);
const hubs = await orient(3);
const steps = await connect("helperApi", "HandleCheckout");
({one, many, blast, hubs, steps})`)
			var one struct {
				Symbol  string
				Callers []string
			}
			if err := json.Unmarshal(v["one"], &one); err != nil || one.Symbol != "HandleCheckout" || len(one.Callers) == 0 {
				t.Errorf("planEdit = %s (%v)", v["one"], err)
			}
			var many struct {
				Plans   []json.RawMessage
				Missing []struct{ Name string }
			}
			if err := json.Unmarshal(v["many"], &many); err != nil || len(many.Plans) != 2 || len(many.Missing) != 1 {
				t.Errorf("planEdits = %s (%v)", v["many"], err)
			}
			var blast struct{ Files []struct{ File string } }
			if err := json.Unmarshal(v["blast"], &blast); err != nil || len(blast.Files) != 2 {
				t.Errorf("blastRadius = %s (%v)", v["blast"], err)
			}
			var hubs []struct{ Label string }
			if err := json.Unmarshal(v["hubs"], &hubs); err != nil || len(hubs) == 0 {
				t.Errorf("orient = %s (%v)", v["hubs"], err)
			}
			var steps []string
			if err := json.Unmarshal(v["steps"], &steps); err != nil || len(steps) == 0 {
				t.Errorf("connect = %s (%v)", v["steps"], err)
			}
		})
	}
}

func TestCodeModuleEdit(t *testing.T) {
	t.Chdir(codeFixture(t))
	v := runModuleProg(t, `import { planEdit, planEdits } from "ctx:edit"
const one = await planEdit("Decorate");
const many = await planEdits(["Decorate", "NoSuchSymbol"]);
({one, many})`)
	var one struct {
		Symbol, File string
		Callers      []string
	}
	if err := json.Unmarshal(v["one"], &one); err != nil || one.Symbol != "Decorate" || one.File != "main.go" || len(one.Callers) == 0 {
		t.Fatalf("planEdit(Decorate) = %s (%v)", v["one"], err)
	}
	var many struct {
		Plans   []json.RawMessage
		Missing []struct{ Name string }
	}
	if err := json.Unmarshal(v["many"], &many); err != nil {
		t.Fatal(err)
	}
	if len(many.Plans) != 1 || len(many.Missing) != 1 || many.Missing[0].Name != "NoSuchSymbol" {
		t.Errorf("a miss must land in `missing`, not throw: %s", v["many"])
	}
}

func TestCodeModuleImpact(t *testing.T) {
	t.Chdir(codeFixture(t))
	v := runModuleProg(t, `import { blastRadius } from "ctx:impact"
const r = await blastRadius(["Decorate", "NoSuchSymbol"], 2);
({r})`)
	var r struct {
		Files   []struct{ File string }
		Missing []struct{ Name string }
	}
	if err := json.Unmarshal(v["r"], &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Files) == 0 || r.Files[0].File != "main.go" || len(r.Missing) != 1 {
		t.Errorf("blastRadius = %s", v["r"])
	}
}

func TestCodeModuleOrient(t *testing.T) {
	t.Chdir(codeFixture(t))
	v := runModuleProg(t, `import { orient, connect } from "ctx:orient"
const hubs = await orient(3);
const steps = await connect("Greet", "Decorate");
({hubs, steps})`)
	var hubs []struct{ Label string }
	if err := json.Unmarshal(v["hubs"], &hubs); err != nil || len(hubs) == 0 {
		t.Errorf("orient returned nothing: %s", v["hubs"])
	}
	var steps []string
	if err := json.Unmarshal(v["steps"], &steps); err != nil || len(steps) == 0 || !strings.Contains(steps[0], "-") {
		t.Errorf("connect(Greet, Decorate) = %s", v["steps"])
	}
}

// A module can only reach the registered ops: it cannot widen privilege.
func TestCodeModulesCannotReachBeyondOps(t *testing.T) {
	rc, out, _ := runCode(t, "", "eval", `import { orient } from "ctx:orient"; typeof ops.ctx.add`, "--json")
	if rc == 0 && strings.Contains(out, `"function"`) {
		t.Fatalf("no write op may exist: %s", out)
	}
}

// The "Chain" recipe agents copy from the skill reference and docs/cli.md must
// itself survive the multi-module envelope (#53: it read q.hits and broke the
// same way findCards did). Each copy is extracted and run against a real store.
func TestCodeModeDocRecipeRunsInModuleScope(t *testing.T) {
	var recipes = map[string]string{}
	for name, p := range map[string]string{
		"skill reference": "../skills/bundled/ctx-optimize/references/code-mode.md",
		"docs/cli.md":     "../../docs/cli.md",
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		i := strings.Index(string(raw), "ops.ctx.query({args: [")
		if i < 0 {
			t.Fatalf("%s: chain recipe not found", name)
		}
		start := strings.LastIndex(string(raw[:i]), "const words")
		end := strings.Index(string(raw[i:]), "```")
		if start < 0 || end < 0 {
			t.Fatalf("%s: cannot extract the recipe", name)
		}
		recipes[name] = string(raw[start : i+end])
	}

	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	repo := fakeMonorepo(t)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	runCLI(t, 0, "init", "--scan", "--yes", "--path", repo)
	runCLI(t, 0, "add", "--path", repo)

	for name, prog := range recipes {
		for _, terms := range []string{`"HandleCheckout"`, `["HandleCheckout"]`} {
			t.Run(name+" "+terms, func(t *testing.T) {
				t.Chdir(filepath.Join(repo, "services", "api"))
				rc, out, errb := runCode(t, "", "run", writeProg(t, prog), "--input", `{"terms":`+terms+`}`, "--json")
				if rc != 0 || !parseResult(t, out).OK {
					t.Fatalf("recipe from %s failed (rc=%d): %s %s", name, rc, out, errb)
				}
			})
		}
	}
}
