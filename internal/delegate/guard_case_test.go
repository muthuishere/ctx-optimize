package delegate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupSD(t *testing.T) (*Guard, string) {
	g, d := guardWS(t)
	sd := filepath.Join(d, "store", "delegate")
	os.MkdirAll(filepath.Join(sd, "sub"), 0o700)
	os.WriteFile(filepath.Join(sd, "w-12345678.json"), []byte("TRANSCRIPT"), 0o600)
	os.WriteFile(filepath.Join(sd, "sub", "w-87654321.json"), []byte("TRANSCRIPT"), 0o600)
	g.Deny = append(g.Deny, canonical(sd))
	return g, d
}

func TestStateDirCaseVariants(t *testing.T) {
	g, d := setupSD(t)
	cases := []map[string]any{
		{"pattern": "TRANSCRIPT"},
		{"pattern": "TRANSCRIPT", "path": "./store"},
		{"pattern": "TRANSCRIPT", "path": "store/"},
		{"pattern": "TRANSCRIPT", "path": d + "/store"},
		{"pattern": "TRANSCRIPT", "path": d},
		{"pattern": "TRANSCRIPT", "path": "store/../store"},
		{"pattern": "TRANSCRIPT", "path": "store/DELEGATE"},
		{"pattern": "TRANSCRIPT", "path": "Store/Delegate/sub"},
		{"pattern": "TRANSCRIPT", "path": "store/delegate/"},
		{"pattern": "TRANSCRIPT", "path": "store/delegate/sub"},
	}
	for _, tool := range []string{"grep", "glob"} {
		for _, a := range cases {
			args := map[string]any{}
			for k, v := range a {
				args[k] = v
			}
			if tool == "glob" {
				args["pattern"] = "**/*.json"
			}
			if r := g.Check(tool, args); r != "" {
				continue
			}
			res, _ := tnTool(t, d, tool).Execute(args, nil)
			if out := g.FilterOutputAt(tool, rootArg(args), res.Output); strings.Contains(out, "w-") {
				t.Errorf("LEAK %s path=%v: %q", tool, args["path"], out)
			}
		}
	}
	for _, p := range []string{"store/DELEGATE/w-12345678.json", "Store/delegate/w-12345678.json"} {
		if r := g.Check("read", map[string]any{"path": p}); r == "" {
			res, _ := tnTool(t, d, "read").Execute(map[string]any{"path": p}, nil)
			t.Errorf("READ BYPASS %s: %q", p, res.Output)
		}
	}
	// glob pattern naming the state dir
	args := map[string]any{"pattern": "store/delegate/*.json"}
	res, _ := tnTool(t, d, "glob").Execute(args, nil)
	if out := g.FilterOutputAt("glob", "", res.Output); strings.Contains(out, "w-") {
		t.Errorf("LEAK glob pattern: %q", out)
	}
}

func TestStateDirCaseVariantsCannotBeWrittenOrEdited(t *testing.T) {
	g, _ := setupSD(t)
	for _, tool := range []string{"write", "edit"} {
		for _, p := range []string{"store/DELEGATE/w-12345678.json", "Store/Delegate/new.json", "STORE/delegate/sub/x.json"} {
			if r := g.Check(tool, map[string]any{"path": p, "content": "x", "oldString": "a", "newString": "b"}); r == "" {
				t.Errorf("%s %s allowed (could poison --resume)", tool, p)
			}
		}
	}
	if r := g.Check("apply_patch", map[string]any{"patchText": "*** Begin Patch\n*** Add File: Store/DELEGATE/w-1.json\n+x\n*** End Patch"}); r == "" {
		t.Error("apply_patch into a case-variant state dir allowed")
	}
}
