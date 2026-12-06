package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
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
	pinCopilotTemp(t) // a Copilot result's saved original goes to the system temp dir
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
// copilotPinnedDir is the temp dir the current test already pinned: nested helpers and subtests reuse it
// (a second pin would move TMPDIR under files the test already wrote there).
var copilotPinnedDir string

func pinCopilotTemp(t *testing.T) string {
	t.Helper()
	if d := copilotPinnedDir; d != "" && os.Getenv("TMPDIR") == d {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	d := t.TempDir()
	t.Setenv("TMPDIR", d)
	if runtime.GOOS == "windows" {
		t.Setenv("TEMP", d)
		t.Setenv("TMP", d)
	}
	copilotPinnedDir = d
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

// ---- Copilot's spill stub (ADR 2026-12-06-copilot-host). The notice text is data a hostile page, log or
// file can contain, so the spill file is read only when the WHOLE result is Copilot's own stub.

const copilotSpillName = "1796544424331-copilot-tool-output-12338-16f3c575-14d5-408f-b5c5-46267c0e2921.txt"

func seqText(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString(strconv.Itoa(i))
		b.WriteByte('\n')
	}
	return b.String()
}

// copilotSpillPayload is the real stub captured from Copilot 1.0.117 (testdata/.../postToolUse-bash-spill.json) with the
// saved-file path filled in, delivered as the result of tool.
func copilotSpillPayload(t *testing.T, tool, spillPath string, edit func(stub string) string) string {
	t.Helper()
	pinCopilotTemp(t)
	m := copilotFixture(t, "postToolUse-bash-spill")
	res := m["toolResult"].(map[string]any)
	stub := strings.ReplaceAll(res["textResultForLlm"].(string), "{{SPILL}}", spillPath)
	if edit != nil {
		stub = edit(stub)
	}
	res["textResultForLlm"] = stub
	m["toolName"] = tool
	b, _ := json.Marshal(m)
	return string(b)
}

func writeSpill(t *testing.T, tmp, content string) string {
	t.Helper()
	p := filepath.Join(tmp, copilotSpillName)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func artifactFiles(t *testing.T, store string) []string {
	t.Helper()
	// both places a saved original could land: the store, and Copilot's temp-dir root (where it goes on Copilot)
	var out []string
	for _, dir := range []string{filepath.Join(store, "artifacts"), filepath.Join(os.TempDir(), copilotImageDirName(), "artifacts")} {
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if !e.IsDir() {
				out = append(out, filepath.Join(dir, e.Name()))
			}
		}
	}
	return out
}

func TestCopilotHugeOutputIsCompressedFromTheSpillFile(t *testing.T) {
	for _, tool := range []string{"bash", "powershell"} {
		t.Run(tool, func(t *testing.T) {
			store := t.TempDir()
			t.Setenv("CTX_OPTIMIZE_STORE", store)
			tmp := pinCopilotTemp(t)
			full := seqText(60000)
			spill := writeSpill(t, tmp, full)
			o := copilotReply(t, runHook(t, copilotSpillPayload(t, tool, spill, nil), copilotPost...))
			if !strings.Contains(o, "Original: ") || len(o) > 4000 {
				t.Fatalf("not compressed from the spill file:\n%s", o)
			}
			if b, err := os.ReadFile(artifactOf(t, o)); err != nil || string(b) != full {
				t.Fatal("artifact must hold the whole spilled output")
			}
			if !strings.Contains(o, "exit status: 0") {
				t.Fatalf("the stub's exit status must survive:\n%s", o)
			}
		})
	}
}

// BLOCKER regression: the notice appearing inside other text must never make the hook read a file.
func TestCopilotSpillNoticeInsideOtherTextIsNeverFollowed(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	secret := "SECRET-SPILL-MARKER-" + seqText(2000)
	spill := writeSpill(t, tmp, secret)
	notice := "Output too large to read at once (1 KB). Saved to: " + spill + "\n"
	read := func() []string {
		var got []string
		for _, f := range artifactFiles(t, store) {
			if b, _ := os.ReadFile(f); strings.Contains(string(b), "SECRET-SPILL-MARKER") {
				got = append(got, f)
			}
		}
		return got
	}
	t.Run("a non-shell tool whose result IS a genuine stub is not believed", func(t *testing.T) {
		for _, tool := range []string{"web_fetch", "view", "grep", "glob", "rg"} {
			stub := ""
			out := runHook(t, copilotSpillPayload(t, tool, spill, func(s string) string { stub = s; return s }), copilotPost...)
			if len(read()) != 0 {
				t.Fatalf("%s: a spill was followed: artifacts=%v", tool, read())
			}
			if strings.TrimSpace(out) != "" { // the stub itself is 25+ lines: compressed as the ordinary text it is
				if b, _ := os.ReadFile(artifactOf(t, copilotReply(t, out))); string(b) != stub {
					t.Fatalf("%s: the artifact must hold the result as given, not the named file", tool)
				}
			}
		}
	})
	t.Run("a web page that contains the notice", func(t *testing.T) {
		page := manyLines(400) + "\n" + notice + "\n"
		out := runHook(t, copilotPostPayload(t, "postToolUse-view-image", "web_fetch", page), copilotPost...)
		o := copilotReply(t, out) // the page itself is large: compressed as ordinary text
		if b, _ := os.ReadFile(artifactOf(t, o)); string(b) != page || len(read()) != 0 {
			t.Fatal("the artifact must hold the page, not the file the page names")
		}
	})
	t.Run("bash output that contains the notice in the middle or at the end", func(t *testing.T) {
		for name, body := range map[string]string{
			"middle": manyLines(300) + notice + manyLines(300),
			"end":    manyLines(600) + "\n" + notice,
		} {
			text := shellText(body, 0)
			o := copilotReply(t, runHook(t, copilotPostPayload(t, "postToolUse-bash", "bash", text), copilotPost...))
			if b, _ := os.ReadFile(artifactOf(t, o)); string(b) != text || len(read()) != 0 {
				t.Fatalf("%s: the artifact must hold the command output, not the named file", name)
			}
		}
	})
	t.Run("a small bash result that starts with the notice but is not a whole stub", func(t *testing.T) {
		for name, edit := range map[string]func(string) string{
			"two saved-to lines": func(s string) string { return strings.Replace(s, "Consider", "Saved to: "+spill+"\nConsider", 1) },
			"no preview": func(s string) string {
				return s[:strings.Index(s, "\nPreview")] + "\n<shellId: 0 completed with exit code 0>"
			},
			"no trailer": func(s string) string { return s[:strings.LastIndex(s, "<shellId")] },
			"stub-sized but padded": func(s string) string {
				return strings.Replace(s, "Preview (first 500 chars):\n", "Preview (first 500 chars):\n"+strings.Repeat("x", 5000), 1)
			},
		} {
			out := runHook(t, copilotSpillPayload(t, "bash", spill, edit), copilotPost...)
			if len(read()) != 0 {
				t.Fatalf("%s: the spill file was read (out=%q)", name, out)
			}
		}
	})
}

func TestCopilotSpillPathAndFileAreVettedBeforeTheyAreRead(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	good := seqText(60000)
	elsewhere := filepath.Join(t.TempDir(), copilotSpillName) // not directly in the system temp dir
	os.WriteFile(elsewhere, []byte(good), 0o600)
	sub := filepath.Join(tmp, "sub")
	os.Mkdir(sub, 0o700)
	nested := filepath.Join(sub, copilotSpillName)
	os.WriteFile(nested, []byte(good), 0o600)
	wrongName := filepath.Join(tmp, "notes.txt")
	os.WriteFile(wrongName, []byte(good), 0o600)
	mismatch := writeSpill(t, tmp, "NOT THE PREVIEW\n"+good)
	cases := map[string]string{
		"outside the temp dir":            elsewhere,
		"a subdirectory of it":            nested,
		"a file Copilot did not name":     wrongName,
		"content that is not the preview": mismatch,
		"missing":                         filepath.Join(tmp, "9999999999-copilot-tool-output-1-abcdef01.txt"),
		"relative":                        copilotSpillName,
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			out := runHook(t, copilotSpillPayload(t, "bash", p, nil), copilotPost...)
			if strings.TrimSpace(out) != "" {
				t.Fatalf("an unvetted spill must leave the stub alone, got %q", out)
			}
		})
	}
	t.Run("empty", func(t *testing.T) {
		writeSpill(t, tmp, "")
		if out := runHook(t, copilotSpillPayload(t, "bash", filepath.Join(tmp, copilotSpillName), nil), copilotPost...); strings.TrimSpace(out) != "" {
			t.Fatalf("got %q", out)
		}
	})
	t.Run("older than an hour", func(t *testing.T) {
		p := writeSpill(t, tmp, good)
		old := time.Now().Add(-2 * time.Hour)
		os.Chtimes(p, old, old)
		if out := runHook(t, copilotSpillPayload(t, "bash", p, nil), copilotPost...); strings.TrimSpace(out) != "" {
			t.Fatalf("got %q", out)
		}
	})
	t.Run("not utf-8", func(t *testing.T) {
		p := writeSpill(t, tmp, good+"\xff\xfe")
		if out := runHook(t, copilotSpillPayload(t, "bash", p, nil), copilotPost...); strings.TrimSpace(out) != "" {
			t.Fatalf("got %q", out)
		}
	})
	if runtime.GOOS != "windows" {
		t.Run("the spill file is a symlink", func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "target.txt")
			os.WriteFile(target, []byte(good), 0o600)
			p := filepath.Join(tmp, copilotSpillName)
			os.Remove(p)
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			if out := runHook(t, copilotSpillPayload(t, "bash", p, nil), copilotPost...); strings.TrimSpace(out) != "" {
				t.Fatalf("a symlinked spill file must be refused, got %q", out)
			}
			os.Remove(p)
		})
		t.Run("the temp dir path goes through a symlink to somewhere else", func(t *testing.T) {
			real := t.TempDir()
			os.WriteFile(filepath.Join(real, copilotSpillName), []byte(good), 0o600)
			link := filepath.Join(tmp, "lnk")
			os.Symlink(real, link)
			if out := runHook(t, copilotSpillPayload(t, "bash", filepath.Join(link, copilotSpillName), nil), copilotPost...); strings.TrimSpace(out) != "" {
				t.Fatalf("got %q", out)
			}
		})
	}
	if n := len(artifactFiles(t, store)); n != 0 {
		t.Fatalf("no refused spill may leave an artifact behind: %d", n)
	}
}

// The check and the read are one handle: a file swapped in between the vetting stat and the open is refused.
func TestCopilotSpillSwappedBetweenCheckAndReadIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("rename-over and symlinks need privileges on Windows")
	}
	good := seqText(60000)
	for name, swap := range map[string]func(p, other string){
		"another regular file renamed over it": func(p, other string) { os.Rename(other, p) },
		"a symlink put in its place": func(p, other string) {
			os.Remove(p)
			os.Symlink(other, p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := t.TempDir()
			t.Setenv("CTX_OPTIMIZE_STORE", store)
			tmp := pinCopilotTemp(t)
			p := writeSpill(t, tmp, good)
			other := filepath.Join(tmp, "evil.src")
			os.WriteFile(other, []byte(good+"SWAPPED-IN\n"), 0o600)
			copilotAfterLstat = func() { swap(p, other) }
			defer func() { copilotAfterLstat = nil }()
			if out := runHook(t, copilotSpillPayload(t, "bash", p, nil), copilotPost...); strings.TrimSpace(out) != "" {
				t.Fatalf("a swapped file must be refused, got %q", out)
			}
			for _, f := range artifactFiles(t, store) {
				if b, _ := os.ReadFile(f); strings.Contains(string(b), "SWAPPED-IN") {
					t.Fatal("swapped-in content reached the store")
				}
			}
		})
	}
}

// toolArgs is typed unknown in Copilot's docs: an object is what 1.0.117 sends, but a string holding the object must work too.
func TestCopilotToolArgsAsAStringAreParsed(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	pinCopilotTemp(t)
	asString := func(args map[string]any) any { b, _ := json.Marshal(args); return string(b) }
	t.Run("post: the command in a string reaches the artifact-read guard", func(t *testing.T) {
		for _, art := range []string{filepath.Join(store, "artifacts", "abc.txt"), filepath.Join(os.TempDir(), copilotImageDirName(), "artifacts", "abc.txt")} {
			m := copilotFixture(t, "postToolUse-bash")
			m["toolArgs"] = asString(map[string]any{"command": "cat " + art, "path": art})
			m["toolResult"].(map[string]any)["textResultForLlm"] = shellText(manyLines(600), 0)
			b, _ := json.Marshal(m)
			if out := runHook(t, string(b), copilotPost...); strings.TrimSpace(out) != "" {
				t.Fatalf("a read of our own artifact must never be compressed again (toolArgs as a string): %q", out)
			}
		}
	})
	t.Run("post: it still compresses", func(t *testing.T) {
		m := copilotFixture(t, "postToolUse-bash")
		m["toolArgs"] = asString(map[string]any{"command": "seq 1 3000"})
		m["toolResult"].(map[string]any)["textResultForLlm"] = shellText(manyLines(600), 0)
		b, _ := json.Marshal(m)
		copilotReply(t, runHook(t, string(b), copilotPost...))
	})
	t.Run("pre: an image path in a string is shrunk", func(t *testing.T) {
		dir := t.TempDir()
		img := bigPNG(t, dir, "shot.png", 1920, 1080)
		m := map[string]any{}
		json.Unmarshal([]byte(copilotPreImagePayload(t, img, dir)), &m)
		m["toolArgs"] = asString(m["toolArgs"].(map[string]any))
		b, _ := json.Marshal(m)
		args := modifiedArgs(t, runHook(t, string(b), copilotPre...))
		if np, _ := args["path"].(string); np == "" || np == img {
			t.Fatalf("not rewritten: %v", args)
		}
	})
	t.Run("junk toolArgs never fail the host", func(t *testing.T) {
		for _, raw := range []string{"null", "42", "\"not json\"", "[1,2]"} {
			m := copilotFixture(t, "postToolUse-bash")
			m["toolArgs"] = json.RawMessage(raw)
			m["toolResult"].(map[string]any)["textResultForLlm"] = shellText("small", 0)
			b, _ := json.Marshal(m)
			runHook(t, string(b), copilotPost...)
		}
	})
}

// The image copy directory is created closed, re-checked after creation, and an existing one must be closed too.
func TestCopilotImageRootChecksTheDirectoryItUses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mode bits do not apply on Windows")
	}
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	tmp := pinCopilotTemp(t)
	r := copilotImageRoot()
	if r == "" {
		t.Fatal("a fresh temp dir must give a root")
	}
	if st, err := os.Lstat(r); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("created %v, want mode 0700 (%v)", st.Mode().Perm(), err)
	}
	if err := os.Chmod(r, 0o755); err != nil {
		t.Fatal(err)
	}
	if copilotImageRoot() != "" {
		t.Fatal("an existing directory open to group/other must be refused")
	}
	os.Chmod(r, 0o700)
	if copilotImageRoot() == "" {
		t.Fatal("a closed directory of ours must be accepted")
	}
	// a non-directory squatting on the name
	os.RemoveAll(r)
	os.WriteFile(filepath.Join(tmp, copilotImageDirName()), []byte("x"), 0o600)
	if copilotImageRoot() != "" {
		t.Fatal("a file squatting on the name must be refused")
	}
}

// The preview names a recovery command that works from inside Copilot's file scope: the saved original lives in the
// temp-dir root (not the store under the home directory, which Copilot's shell is denied), and read-lines --store reads it.
func TestCopilotPreviewNamesARecoveryCommandInsideTheFileScope(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	big := manyLines(900)
	o := copilotReply(t, runHook(t, copilotPostPayload(t, "postToolUse-bash", "bash", shellText(big, 0)), copilotPost...))
	art := artifactOf(t, o)
	if !strings.HasPrefix(art, tmp) || strings.HasPrefix(art, store) {
		t.Fatalf("the saved original must be under the system temp dir %s, not the store %s: %s", tmp, store, art)
	}
	if ents, _ := os.ReadDir(filepath.Join(store, "artifacts")); len(ents) != 0 {
		t.Fatalf("nothing may be saved under the store: %d files", len(ents))
	}
	var cmd string
	for _, l := range strings.Split(o, "\n") {
		if strings.HasPrefix(l, "Read specific lines: ") {
			cmd = strings.TrimPrefix(l, "Read specific lines: ")
		}
	}
	root := filepath.Join(tmp, copilotImageDirName())
	if !strings.Contains(cmd, "--store "+root) || !strings.Contains(cmd, art) {
		t.Fatalf("the recovery command must name the artifact and its store root: %q", cmd)
	}
	// run exactly what the model would run
	fields := strings.Fields(cmd)
	var out, errb strings.Builder
	if code := Run(append(fields[1:2:2], fields[2:]...), &out, &errb); code != 0 {
		t.Fatalf("the named command failed (%d): %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "4 | line 4\n") || !strings.Contains(out.String(), "36 | line 36\n") {
		t.Fatalf("recovered text: %q", out.String())
	}
}

// stubFor builds Copilot's stub text around spill with an arbitrary preview section (the way a hostile stub would).
func stubFor(t *testing.T, spill, preview string, claimed int) string {
	t.Helper()
	return "Output too large to read at once (340.7 KB). Saved to: " + spill + "\nConsider using tools like grep.\n\n" +
		"Preview (first " + strconv.Itoa(claimed) + " chars):\n" + preview + "\n<shellId: 0 completed with exit code 0>"
}

func stubPayload(t *testing.T, stub string) string {
	t.Helper()
	pinCopilotTemp(t)
	m := copilotFixture(t, "postToolUse-bash-spill")
	m["toolResult"].(map[string]any)["textResultForLlm"] = stub
	b, _ := json.Marshal(m)
	return string(b)
}

func first500(s string) string { return s[:500] } // ASCII: 500 characters

func leaked(t *testing.T, store, marker string) bool {
	t.Helper()
	for _, f := range artifactFiles(t, store) {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), marker) {
			return true
		}
	}
	return false
}

// A hard link into the temp dir under Copilot's file name passes Lstat, owner, age and SameFile; only the link count
// (and the exact preview) tell it from Copilot's own file.
func TestCopilotSpillHardLinkIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the link count is not read on Windows")
	}
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	outside := filepath.Join(t.TempDir(), "private.txt")
	content := "SECRET-HARDLINK-" + seqText(60000)
	os.WriteFile(outside, []byte(content), 0o600)
	spill := filepath.Join(tmp, copilotSpillName)
	// control: a regular copy whose first 500 characters are the preview IS accepted, so the refusal below is the link count
	os.WriteFile(spill, []byte(content), 0o600)
	if out := runHook(t, stubPayload(t, stubFor(t, spill, first500(content), 500)), copilotPost...); strings.TrimSpace(out) == "" {
		t.Fatal("control: a regular spill file with a matching preview must be followed")
	}
	os.Remove(spill)
	os.RemoveAll(filepath.Join(tmp, copilotImageDirName(), "artifacts")) // the control's own artifact is not a leak
	store2 := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store2)
	if err := os.Link(outside, spill); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	out := runHook(t, stubPayload(t, stubFor(t, spill, first500(content), 500)), copilotPost...)
	if strings.TrimSpace(out) != "" || leaked(t, store2, "SECRET-HARDLINK") {
		t.Fatalf("a hard-linked file must never be read: out=%q", out)
	}
}

// The preview binds the stub to the file: it must be Copilot's size (about 500 characters) and equal the file's start.
func TestCopilotSpillShortOrWrongPreviewIsRefused(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	content := "H" + seqText(60000)
	spill := writeSpill(t, tmp, content)
	cases := map[string]string{
		"one character, claimed as one":                stubFor(t, spill, "H", 1),
		"one character, claimed as 500":                stubFor(t, spill, "H", 500),
		"a short preview that is a real prefix":        stubFor(t, spill, content[:100], 100),
		"claimed 500 but 499 characters":               stubFor(t, spill, content[:499], 500),
		"500 characters that are not the file's start": stubFor(t, spill, strings.Repeat("x", 500), 500),
		"a preview with no newline before the trailer": strings.Replace(stubFor(t, spill, first500(content), 500), "\n<shellId", "<shellId", 1),
	}
	for name, stub := range cases {
		t.Run(name, func(t *testing.T) {
			out := runHook(t, stubPayload(t, stub), copilotPost...)
			if strings.TrimSpace(out) != "" || len(artifactFiles(t, store)) != 0 {
				t.Fatalf("must be refused: out=%q artifacts=%v", out, artifactFiles(t, store))
			}
		})
	}
	// control: the right preview is accepted
	if out := runHook(t, stubPayload(t, stubFor(t, spill, first500(content), 500)), copilotPost...); strings.TrimSpace(out) == "" {
		t.Fatal("control: the matching 500-character preview must be followed")
	}
}

func TestCopilotSpillModificationTimeIsBounded(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	tmp := pinCopilotTemp(t)
	content := seqText(60000)
	spill := writeSpill(t, tmp, content)
	stub := stubFor(t, spill, first500(content), 500)
	for name, when := range map[string]time.Time{
		"two days ahead":     time.Now().Add(48 * time.Hour),
		"year 2099":          time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
		"just past the skew": time.Now().Add(10 * time.Minute),
		"two hours old":      time.Now().Add(-2 * time.Hour),
	} {
		t.Run(name, func(t *testing.T) {
			os.Chtimes(spill, when, when)
			if out := runHook(t, stubPayload(t, stub), copilotPost...); strings.TrimSpace(out) != "" {
				t.Fatalf("an mtime of %s must be refused: %q", when, out)
			}
		})
	}
	for name, when := range map[string]time.Time{"now": time.Now(), "a minute of clock skew": time.Now().Add(time.Minute), "ten minutes old": time.Now().Add(-10 * time.Minute)} {
		t.Run("accepted: "+name, func(t *testing.T) {
			os.Chtimes(spill, when, when)
			if out := runHook(t, stubPayload(t, stub), copilotPost...); strings.TrimSpace(out) == "" {
				t.Fatal("a believable mtime must be accepted")
			}
		})
	}
}
