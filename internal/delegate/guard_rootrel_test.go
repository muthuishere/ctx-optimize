package delegate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

func tnTool(t *testing.T, d, name string) tn.Tool {
	for _, tl := range tn.CreateBuiltinToolsWith(tn.BuiltinsConfig{BaseDir: d, ConfineToBaseDir: true}) {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatal(name)
	return tn.Tool{}
}

// grep/glob emit paths relative to the SEARCH ROOT, the filter joins them to the workspace.
func TestGrepGlobPathsAreRelativeToTheSearchRoot(t *testing.T) {
	g, d := guardWS(t)
	sd := filepath.Join(d, "store", "delegate")
	os.MkdirAll(sd, 0o700)
	os.WriteFile(filepath.Join(sd, "w-12345678.json"), []byte("TRANSCRIPT apikey"), 0o600)
	g.Deny = append(g.Deny, canonical(sd))
	for _, tool := range []string{"grep", "glob"} {
		args := map[string]any{"pattern": "TRANSCRIPT", "path": "store"}
		if tool == "glob" {
			args["pattern"] = "**/*.json"
		}
		if r := g.Check(tool, args); r != "" {
			t.Logf("%s refused: %s", tool, r)
			continue
		}
		res, _ := tnTool(t, d, tool).Execute(args, nil)
		if out := g.FilterOutput(tool, res.Output); strings.Contains(out, "w-12345678") {
			t.Errorf("LEAK via %s path=store: %q", tool, out)
		}
	}
}

// Symlink inside the workspace pointing at the state dir.
func TestSymlinkedStateDirCannotBeSearched(t *testing.T) {
	g, d := guardWS(t)
	sd := filepath.Join(t.TempDir(), "delegate")
	os.MkdirAll(sd, 0o700)
	os.WriteFile(filepath.Join(sd, "w-12345678.json"), []byte("TRANSCRIPT"), 0o600)
	g.Deny = append(g.Deny, canonical(sd))
	os.Symlink(sd, filepath.Join(d, "lnk"))
	for _, tool := range []string{"grep", "glob"} {
		args := map[string]any{"pattern": "TRANSCRIPT"}
		if tool == "glob" {
			args["pattern"] = "**/*"
		}
		res, _ := tnTool(t, d, tool).Execute(args, nil)
		if out := g.FilterOutput(tool, res.Output); strings.Contains(out, "w-1234") {
			t.Errorf("LEAK via %s symlink: %q", tool, out)
		}
		args["path"] = "lnk"
		if r := g.Check(tool, args); r == "" {
			t.Errorf("%s path=lnk allowed", tool)
		}
	}
}

// Same root-relative issue for denied names: a secret dir passed as grep root.
func TestPatchHeaderVariantsAreRefused(t *testing.T) {
	g, _ := guardWS(t)
	for _, h := range []string{"*** Update File:\t.git/config", "*** Update File:  .git/config", "*** Update File: .git/config\r", "*** Update File: ./.git/config", "*** Update File: .GIT/config", "*** Add File: src//.env"} {
		p := "*** Begin Patch\n" + h + "\n+x\n*** End Patch"
		if r := g.Check("apply_patch", map[string]any{"patchText": p}); r == "" {
			t.Errorf("ALLOWED header %q", h)
		}
	}
}

func TestBuildAndLinkerFlagsAreRefused(t *testing.T) {
	g, _ := guardWS(t)
	for _, c := range []string{"go test -exec x ./...", "go test ./... -args -test.coverprofile c", "go test -EXEC=x ./...", "go test ---toolexec=x ./...", "go test -ldflags=-extld=./x.sh ./...", "go test -gcflags=-D=x ./...", "go test -compiler=gccgo ./...", "go test -gccgoflags=x ./..."} {
		if r := g.Check("bash", map[string]any{"command": c}); r == "" {
			t.Errorf("ALLOWED: %s", c)
		}
	}
}

func TestFilterOutputAtResolvesAgainstTheSearchRoot(t *testing.T) {
	g, d := guardWS(t)
	sd := filepath.Join(d, "store", "delegate")
	os.MkdirAll(sd, 0o700)
	g.Deny = append(g.Deny, canonical(sd))
	if out := g.FilterOutputAt("glob", "store", "delegate/w-1.json"); out != "" {
		t.Errorf("leak: %q", out)
	}
	if out := g.FilterOutputAt("grep", "store", "delegate/w-1.json:1:x"); out != "" {
		t.Errorf("leak: %q", out)
	}
	if out := g.FilterOutputAt("glob", "store", "other/file.txt"); out == "" {
		t.Error("an unrelated file was dropped")
	}
	// the secret-name rule also applies to root-relative paths
	if out := g.FilterOutputAt("grep", "app", ".env:1:K=v"); out != "" {
		t.Errorf("leak: %q", out)
	}
}
