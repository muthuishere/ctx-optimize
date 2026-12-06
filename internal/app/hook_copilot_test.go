package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Payloads are real ones captured from GitHub Copilot CLI 1.0.117
// (testdata/copilot/1.0.117): camelCase, tool_result as toolResult.textResultForLlm, and a
// reply of {"modifiedResult":{...}} / {"modifiedArgs":{...}}. ADR 2026-12-06-copilot-host.

var copilotPost = []string{"post-tool", "--host", "copilot"}
var copilotPre = []string{"pre-tool", "--host", "copilot"}

func copilotFixture(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "copilot", "1.0.117", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// copilotPostPayload replaces the result text (and optionally the tool) of a captured postToolUse payload.
func copilotPostPayload(t *testing.T, fixture, tool, text string) string {
	t.Helper()
	m := copilotFixture(t, fixture)
	if tool != "" {
		m["toolName"] = tool
	}
	if text != "" {
		m["toolResult"].(map[string]any)["textResultForLlm"] = text
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func shellText(body string, code int) string {
	return body + "<shellId: 0 completed with exit code " + string(rune('0'+code)) + ">"
}

func copilotReply(t *testing.T, out string) string {
	t.Helper()
	var r struct {
		ModifiedResult struct {
			ResultType       string `json:"resultType"`
			TextResultForLlm string `json:"textResultForLlm"`
		} `json:"modifiedResult"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.ModifiedResult.ResultType != "success" || r.ModifiedResult.TextResultForLlm == "" {
		t.Fatalf("not a modifiedResult reply: %q (%v)", out, err)
	}
	return r.ModifiedResult.TextResultForLlm
}

func compressRows(t *testing.T, root string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	return string(b)
}

func TestCopilotCompressesBashViewGrepGlobAndWebFetch(t *testing.T) {
	for _, c := range []struct {
		fixture, tool string
		shell         bool
	}{
		{"postToolUse-bash", "bash", true},
		{"postToolUse-bash", "powershell", true},
		{"postToolUse-view-image", "view", false},
		{"postToolUse-view-image", "grep", false},
		{"postToolUse-view-image", "glob", false},
		{"postToolUse-view-image", "web_fetch", false},
	} {
		t.Run(c.tool+"/"+c.fixture, func(t *testing.T) {
			t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
			big := manyLines(600)
			text := big
			if c.shell {
				text = shellText(big, 0)
			}
			o := copilotReply(t, runHook(t, copilotPostPayload(t, c.fixture, c.tool, text), copilotPost...))
			if !strings.Contains(o, "40 | ERROR: Compilation failed") || !strings.Contains(o, "Original: ") {
				t.Fatalf("not compressed:\n%s", o)
			}
			if len(o) >= len(text) {
				t.Fatalf("preview (%d) not smaller than the output (%d)", len(o), len(text))
			}
			if b, err := os.ReadFile(artifactOf(t, o)); err != nil || string(b) != text {
				t.Fatal("artifact must hold exactly the tool output")
			}
		})
	}
}

func TestCopilotNonZeroExitKeepsTheErrorAndSaysSo(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	body := manyLines(600)
	o := copilotReply(t, runHook(t, copilotPostPayload(t, "postToolUse-bash-exit3", "", shellText(body, 3)), copilotPost...))
	if !strings.Contains(o, "ERROR: Compilation failed") || !strings.Contains(o, "Original: ") {
		t.Fatalf("the error line must survive:\n%s", o)
	}
	if !strings.Contains(o, "exit status: 3") {
		t.Fatalf("the real exit status (from the shellId trailer) must be reported:\n%s", o)
	}
}

func TestCopilotSmallAndUnfinishedAndUnlistedResultsPassThrough(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	big := manyLines(600)
	cases := []struct{ name, payload, reason string }{
		{"small", copilotPostPayload(t, "postToolUse-bash", "", ""), "below-threshold"},
		{"no-trailer", copilotPostPayload(t, "postToolUse-bash", "", big), "not-final"},
		{"edit", copilotPostPayload(t, "postToolUse-view-image", "edit", big), "tool-not-allowed"},
		{"task", copilotPostPayload(t, "postToolUse-view-image", "task", big), "tool-not-allowed"},
	}
	for _, c := range cases {
		if out := runHook(t, c.payload, copilotPost...); strings.TrimSpace(out) != "" {
			t.Fatalf("%s: no reply expected, got %q", c.name, out)
		}
		if rows := compressRows(t, root); !strings.Contains(rows, `"reason":"`+c.reason+`"`) {
			t.Fatalf("%s: want a %s row:\n%s", c.name, c.reason, rows)
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(root, "artifacts")); len(ents) != 0 {
		t.Fatalf("nothing may be saved when nothing is replaced: %d files", len(ents))
	}
}

func TestCopilotFailedToolAndUnknownShapesPassThrough(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	m := copilotFixture(t, "postToolUse-bash")
	m["toolResult"] = map[string]any{"resultType": "failure", "textResultForLlm": shellText(manyLines(600), 0)}
	b, _ := json.Marshal(m)
	for name, payload := range map[string]string{
		"failure result": string(b),
		"no toolResult":  `{"sessionId":"s","cwd":"/x","toolName":"bash","toolArgs":{"command":"ls"}}`,
		"snake_case":     `{"session_id":"s","tool_name":"Bash","tool_input":{"command":"ls"},"tool_result":{"result_type":"success","text_result_for_llm":"x"}}`,
		"not json":       "{",
		"empty":          "",
	} {
		if out := runHook(t, payload, copilotPost...); strings.TrimSpace(out) != "" {
			t.Fatalf("%s: a result we cannot shape must reach the model whole, got %q", name, out)
		}
	}
}

func TestCopilotReadOfOurOwnArtifactIsNeverCompressedAgain(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	first := copilotReply(t, runHook(t, copilotPostPayload(t, "postToolUse-view-image", "view", manyLines(600)), copilotPost...))
	m := copilotFixture(t, "postToolUse-view-image")
	m["toolArgs"] = map[string]any{"path": artifactOf(t, first)}
	m["toolResult"].(map[string]any)["textResultForLlm"] = manyLines(600)
	b, _ := json.Marshal(m)
	if out := runHook(t, string(b), copilotPost...); strings.TrimSpace(out) != "" {
		t.Fatalf("a deliberate recovery read must come back whole: %q", out)
	}
}

func TestCopilotSwitchOffLeavesTheResultAlone(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"off","compress_audit":"on"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := runHookRaw(t, copilotPostPayload(t, "postToolUse-bash", "", shellText(manyLines(600), 0)), copilotPost...); strings.TrimSpace(out) != "" {
		t.Fatalf("switched off: the result must go through as-is: %q", out)
	}
	if rows := compressRows(t, root); !strings.Contains(rows, `"reason":"disabled"`) || !strings.Contains(rows, `"host":"copilot"`) {
		t.Fatalf("want a copilot disabled row:\n%s", rows)
	}
}

func TestCopilotStatsRowsCarryHostAndTool(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	runHook(t, copilotPostPayload(t, "postToolUse-bash", "", shellText(manyLines(600), 0)), copilotPost...)
	runHook(t, copilotPostPayload(t, "postToolUse-view-image", "view", manyLines(600)), copilotPost...)
	rows := compressRows(t, root)
	for _, want := range []string{`"host":"copilot"`, `"tool":"bash"`, `"tool":"read"`, `"outcome":"compressed"`} {
		if !strings.Contains(rows, want) {
			t.Fatalf("rows lack %s:\n%s", want, rows)
		}
	}
}

// ---- preToolUse: image shrink into the temp directory ----

func copilotPreImagePayload(t *testing.T, path, cwd string) string {
	t.Helper()
	m := copilotFixture(t, "preToolUse-view")
	m["toolArgs"] = map[string]any{"path": path}
	m["cwd"] = cwd
	b, _ := json.Marshal(m)
	return string(b)
}

// pinCopilotTemp points the system temp directory (where Copilot's copies live) into the test tree.
func pinCopilotTemp(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	t.Setenv("TMPDIR", d)
	if runtime.GOOS == "windows" {
		t.Setenv("TEMP", d)
		t.Setenv("TMP", d)
	}
	return d
}

func modifiedArgs(t *testing.T, out string) map[string]any {
	t.Helper()
	var r struct {
		Args map[string]any `json:"modifiedArgs"`
		Perm string         `json:"permissionDecision"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Args == nil {
		t.Fatalf("not a modifiedArgs reply: %q (%v)", out, err)
	}
	if r.Perm != "" {
		t.Fatalf("the hook must never auto-approve, got permissionDecision=%q", r.Perm)
	}
	return r.Args
}

func TestCopilotPreToolShrinksIntoTheSystemTempDirNotTheStore(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	before, _ := os.ReadFile(img)
	args := modifiedArgs(t, runHook(t, copilotPreImagePayload(t, img, dir), copilotPre...))
	np, _ := args["path"].(string)
	if np == "" || np == img {
		t.Fatalf("the view must be pointed at our smaller copy: %v", args)
	}
	if !strings.HasPrefix(np, tmp) || strings.HasPrefix(np, store) {
		t.Fatalf("Copilot reads only the working dir and the temp dir; the copy must be under %s, not the store: %s", tmp, np)
	}
	if w, h := dimsOf(t, np); w != 1024 || h != 576 {
		t.Errorf("copy is %dx%d, want 1024x576", w, h)
	}
	if after, _ := os.ReadFile(img); string(after) != string(before) {
		t.Fatal("the user's file must not be touched")
	}
	rows, _ := os.ReadFile(filepath.Join(store, "compress.ndjson"))
	if !strings.Contains(string(rows), `"host":"copilot"`) || !strings.Contains(string(rows), `"kind":"image"`) {
		t.Fatalf("want a copilot image row:\n%s", rows)
	}
	// the model's own follow-up read of our copy goes through untouched
	if out := runHook(t, copilotPreImagePayload(t, np, dir), copilotPre...); strings.TrimSpace(out) != "" {
		t.Fatalf("a read of our copy must pass through: %q", out)
	}
	// a relative path resolves against cwd, same copy
	rel := modifiedArgs(t, runHook(t, copilotPreImagePayload(t, "shot.png", dir), copilotPre...))
	if rp, _ := rel["path"].(string); rp != np {
		t.Fatalf("relative path: %q vs %q", rp, np)
	}
}

func TestCopilotPreToolLeavesSmallImagesTextAndSwitchOffAlone(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	pinCopilotTemp(t)
	dir := t.TempDir()
	small := bigPNG(t, dir, "small.png", 400, 300)
	for name, p := range map[string]string{"small image": small, "text file": filepath.Join(dir, "notes.txt"), "gif": filepath.Join(dir, "a.gif")} {
		if out := runHook(t, copilotPreImagePayload(t, p, dir), copilotPre...); strings.TrimSpace(out) != "" {
			t.Fatalf("%s must pass through: %q", name, out)
		}
	}
	big := bigPNG(t, dir, "big.png", 1920, 1080)
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := runHookRaw(t, copilotPreImagePayload(t, big, dir), copilotPre...); strings.TrimSpace(out) != "" {
		t.Fatalf("image switch off: the view must go through as-is: %q", out)
	}
}

func TestCopilotPreToolOnlyTouchesView(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	pinCopilotTemp(t)
	dir := t.TempDir()
	img := bigPNG(t, dir, "big.png", 1920, 1080)
	for _, tool := range []string{"bash", "edit", "create", "grep"} {
		m := copilotFixture(t, "preToolUse-view")
		m["toolName"], m["toolArgs"], m["cwd"] = tool, map[string]any{"path": img}, dir
		b, _ := json.Marshal(m)
		if out := runHook(t, string(b), copilotPre...); strings.TrimSpace(out) != "" {
			t.Fatalf("%s: preToolUse is fail-closed on Copilot, we must stay silent for anything but view: %q", tool, out)
		}
	}
}

func TestCopilotPreToolOCRModeDegradesToShrinkOnCopilot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	tmp := pinCopilotTemp(t)
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"on","compress_audit":"on","compress":{"image_mode":"ocr"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	args := modifiedArgs(t, runHookRaw(t, copilotPreImagePayload(t, img, dir), copilotPre...))
	np, _ := args["path"].(string)
	if !strings.HasPrefix(np, tmp) || !strings.HasSuffix(np, ".png") {
		t.Fatalf("ocr mode on Copilot must give the shrunk image (a card's menu copies would sit outside Copilot's file scope), got %q", np)
	}
	if rows, _ := os.ReadFile(filepath.Join(root, "compress.ndjson")); !strings.Contains(string(rows), copilotFileScopeNote) {
		t.Fatalf("the fallback reason must be recorded:\n%s", rows)
	}
}

func TestCopilotImageRootRefusesASymlinkedOrForeignDirectory(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	tmp := pinCopilotTemp(t)
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(tmp, copilotImageDirName())); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	if out := runHook(t, copilotPreImagePayload(t, img, dir), copilotPre...); strings.TrimSpace(out) != "" {
		t.Fatalf("a symlinked copy directory must not be trusted: %q", out)
	}
	if ents, _ := os.ReadDir(target); len(ents) != 0 {
		t.Fatalf("nothing may be written through the symlink: %d entries", len(ents))
	}
}

func TestCopilotHooksNeverFailTheHost(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	// a preToolUse hook is fail-closed on Copilot: any panic or non-zero exit would DENY the tool call
	for _, args := range [][]string{copilotPre, copilotPost} {
		for _, in := range []string{"", "{", "null", "[]", `{"toolName":"view"}`, `{"toolName":"view","toolArgs":"x"}`, `{"toolName":5}`} {
			rc, out, errb := runWithStdin(t, in, append([]string{"hook"}, args...)...)
			if rc != 0 || errb != "" || strings.TrimSpace(out) != "" {
				t.Fatalf("%v %q: rc=%d stdout=%q stderr=%q", args, in, rc, out, errb)
			}
		}
	}
}

// Copilot swaps a huge shell output for a ~1KB stub and saves the whole thing to a temp file.
func copilotSpillStub(path string) string {
	return "Output too large to read at once (340.7 KB). Saved to: " + path + "\nConsider using tools like grep (for searching), head/tail (for viewing start/end), view with view_range (for specific sections), or jq (for JSON) to examine portions of the output.\n\nPreview (first 500 chars):\nline 1\nline 2\n<shellId: 0 completed with exit code 0>"
}

func TestCopilotHugeOutputIsCompressedFromTheSpillFile(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TEMP", tmp)
	spill := filepath.Join(tmp, "1700000000000-copilot-tool-output-1-abc.txt")
	full := manyLines(6000)
	if err := os.WriteFile(spill, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	o := copilotReply(t, runHook(t, copilotPostPayload(t, "postToolUse-bash", "bash", copilotSpillStub(spill)), copilotPost...))
	if !strings.Contains(o, "40 | ERROR: Compilation failed") || !strings.Contains(o, "Original: ") {
		t.Fatalf("not compressed from the spill file:\n%s", o)
	}
	if b, err := os.ReadFile(artifactOf(t, o)); err != nil || string(b) != full {
		t.Fatal("artifact must hold the whole spilled output")
	}
}

func TestCopilotSpillPathIsVettedBeforeItIsRead(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TEMP", tmp)
	outside := filepath.Join(t.TempDir(), "x.txt") // a different temp dir than TMPDIR
	t.Setenv("TMPDIR", filepath.Join(tmp, "sub"))
	os.MkdirAll(filepath.Join(tmp, "sub"), 0o700)
	os.WriteFile(outside, []byte(manyLines(6000)), 0o600)
	cases := map[string]string{
		"outside the temp dir": outside,
		"missing":              filepath.Join(tmp, "sub", "none.txt"),
		"relative":             "spill.txt",
	}
	empty := filepath.Join(tmp, "sub", "empty.txt")
	os.WriteFile(empty, nil, 0o600)
	cases["empty"] = empty
	bin := filepath.Join(tmp, "sub", "bin.txt")
	os.WriteFile(bin, append([]byte(strings.Repeat("x", 4000)), 0xff, 0xfe), 0o600)
	cases["not utf-8"] = bin
	link := filepath.Join(tmp, "sub", "link.txt")
	if os.Symlink(outside, link) == nil {
		cases["symlink out of the temp dir"] = link
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && name == "relative" {
				t.Skip()
			}
			out := runHook(t, copilotPostPayload(t, "postToolUse-bash", "bash", copilotSpillStub(p)), copilotPost...)
			if strings.TrimSpace(out) != "" {
				t.Fatalf("an unvetted spill path must leave the stub alone, got %q", out)
			}
		})
	}
}
