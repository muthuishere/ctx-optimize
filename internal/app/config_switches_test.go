package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

func switchPayload(cwd string) string {
	return strings.Replace(claudeBashPayload("go build ./...", manyLines(600), "", nil), `"cwd":"/x"`, `"cwd":"`+cwd+`"`, 1)
}

func TestConfigSwitchCLIRoundTrip(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte("{}\n"), 0o644)
	out, _ := runCLI(t, 0, "config", "--path", repo)
	for _, k := range []string{"input_compression = on", "image_compression = on", "output_delegation = on", "all = on"} {
		if !strings.Contains(out, k) {
			t.Fatalf("list lacks %q:\n%s", k, out)
		}
	}
	runCLI(t, 0, "config", "input_compression", "FALSE")
	runCLI(t, 0, "config", "image_compression", "off", "--project", "--path", repo)
	out, _ = runCLI(t, 0, "config", "--path", repo)
	if !strings.Contains(out, "input_compression = off  (global)") || !strings.Contains(out, "image_compression = off  (project)") {
		t.Fatalf("list:\n%s", out)
	}
	if o, _ := runCLI(t, 0, "config", "input_compression", "--path", repo); strings.TrimSpace(o) != "off" {
		t.Fatalf("get: %q", o)
	}
	if _, e := runCLI(t, 1, "config", "all", "maybe"); !strings.Contains(e, "on or off") {
		t.Fatalf("bad value: %q", e)
	}
	b, _ := os.ReadFile(filepath.Join(root, "audit.ndjson"))
	if !strings.Contains(string(b), "config.set input_compression=off") {
		t.Fatalf("not audited: %s", b)
	}
}

func TestOldConfigsSaveByteIdentical(t *testing.T) {
	root := t.TempDir()
	g := "{\n  \"instructions\": \"CLAUDE\",\n  \"hooks\": \"ALL\"\n}\n"
	os.WriteFile(filepath.Join(root, "config.json"), []byte(g), 0o644)
	c, err := store.LoadGlobalConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	store.SaveGlobalConfig(root, c)
	if b, _ := os.ReadFile(filepath.Join(root, "config.json")); string(b) != g {
		t.Fatalf("global drifted:\n%s", b)
	}
	repo := t.TempDir()
	p := "{\n  \"name\": \"x\",\n  \"skills\": \"ALL\"\n}\n"
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte(p), 0o644)
	pc, _ := project.Load(repo)
	project.Save(repo, pc)
	if b, _ := os.ReadFile(filepath.Join(repo, ".ctxoptimize", "config.json")); string(b) != p {
		t.Fatalf("project drifted:\n%s", b)
	}
}

func TestPostToolSwitchOffPassesThroughAndRecords(t *testing.T) {
	for _, key := range []string{"input_compression", "all"} {
		root := t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", root)
		cwd := t.TempDir()
		if out := runHook(t, switchPayload(cwd), "post-tool"); !strings.Contains(out, "updatedToolOutput") {
			t.Fatalf("control: should compress when on: %q", out)
		}
		os.MkdirAll(filepath.Join(cwd, ".ctxoptimize"), 0o755)
		os.WriteFile(filepath.Join(cwd, ".ctxoptimize", "config.json"), []byte(`{"`+key+`":"off"}`), 0o644)
		if out := runHook(t, switchPayload(cwd), "post-tool"); out != "" {
			t.Fatalf("%s off: must pass through untouched, got %q", key, out)
		}
		b, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
		if !strings.Contains(string(b), `"disabled"`) {
			t.Fatalf("%s off: no disabled reason recorded: %s", key, b)
		}
	}
}

func TestPostToolOtherSwitchesDoNotBlockCompression(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	cwd := t.TempDir()
	os.MkdirAll(filepath.Join(cwd, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(cwd, ".ctxoptimize", "config.json"), []byte(`{"image_compression":"off","output_delegation":"off"}`), 0o644)
	if out := runHook(t, switchPayload(cwd), "post-tool"); !strings.Contains(out, "updatedToolOutput") {
		t.Fatalf("compression must stay on: %q", out)
	}
}

func TestPreToolSwitchOffSkipsShrink(t *testing.T) {
	for _, tc := range []struct{ key, other string }{{"image_compression", "input_compression"}, {"all", ""}} {
		store := t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", store)
		dir := t.TempDir()
		img := bigPNG(t, dir, "shot.png", 1920, 1080)
		os.MkdirAll(filepath.Join(dir, ".ctxoptimize"), 0o755)
		os.WriteFile(filepath.Join(dir, ".ctxoptimize", "config.json"), []byte(`{"`+tc.key+`":"off"}`), 0o644)
		if out := runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"); out != "" {
			t.Fatalf("%s off: image must not be rewritten: %q", tc.key, out)
		}
	}
	// input_compression off must NOT stop image shrink.
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	os.MkdirAll(filepath.Join(dir, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(dir, ".ctxoptimize", "config.json"), []byte(`{"input_compression":"off"}`), 0o644)
	if out := runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"); !strings.Contains(out, "updatedInput") {
		t.Fatalf("image shrink must stay on: %q", out)
	}
}

func TestDelegateSwitchOffRefusesWithoutDialing(t *testing.T) {
	for _, key := range []string{"output_delegation", "all"} {
		root := t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", root)
		modelConfig(t, root, "worker:\n  base_url: http://127.0.0.1:1/v1\n  style: openai\n  model: m\n")
		os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"`+key+`":"off"}`), 0o644)
		tf := filepath.Join(t.TempDir(), "task.md")
		os.WriteFile(tf, []byte("do it"), 0o600)
		var out, errb strings.Builder
		code := Run([]string{"delegate", "run", "--task-file", tf}, &out, &errb)
		if code == 0 || !strings.Contains(errb.String(), key) || !strings.Contains(errb.String(), "switched off") || strings.Count(strings.TrimSpace(errb.String()), "\n") > 0 {
			t.Fatalf("%s: %d %q", key, code, errb.String())
		}
		out.Reset()
		Run([]string{"delegate", "status"}, &out, &errb)
		if !strings.Contains(out.String(), "switched off") {
			t.Fatalf("status: %q", out.String())
		}
	}
}
