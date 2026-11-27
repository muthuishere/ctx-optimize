package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/compress"
)

// Payloads follow the spike matrix (openspec/changes/2026-11-27-compress-all-tools/spike.md).

func plainLog(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d of a long result body padding padding\n", i)
	}
	return b.String()
}

func toolPayload(tool string, input map[string]any, resp any, extra map[string]any) string {
	m := map[string]any{"hook_event_name": "PostToolUse", "tool_name": tool, "tool_input": input,
		"tool_response": resp, "session_id": "s1"}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// replacement returns hookSpecificOutput.<field> from the hook's stdout.
func replacement(t *testing.T, out, field string) any {
	t.Helper()
	var r struct {
		H map[string]any `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.H["hookEventName"] != "PostToolUse" {
		t.Fatalf("not a PostToolUse replacement: %.300q", out)
	}
	v, ok := r.H[field]
	if !ok {
		t.Fatalf("no %s in %.300q", field, out)
	}
	return v
}

func TestClaudeReadIsReplacedInItsOwnShape(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	resp := map[string]any{"type": "text", "file": map[string]any{"filePath": "/x/a.log", "content": plainLog(900), "numLines": 900, "startLine": 1, "totalLines": 900}}
	out := runHook(t, toolPayload("Read", map[string]any{"file_path": "/x/a.log"}, resp, nil), "post-tool")
	r := replacement(t, out, "updatedToolOutput").(map[string]any)
	f := r["file"].(map[string]any)
	if r["type"] != "text" || f["filePath"] != "/x/a.log" || f["totalLines"] != float64(900) {
		t.Fatalf("shape not mirrored: %v", r)
	}
	c := f["content"].(string)
	if !strings.Contains(c, "read-lines") || len(c) > 12000 {
		t.Fatalf("content is not a preview: %.200q", c)
	}
}

func TestClaudeGrepGlobWebFetch(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	g := runHook(t, toolPayload("Grep", map[string]any{"pattern": "x"}, map[string]any{"mode": "content", "numFiles": 3, "content": plainLog(900), "numLines": 900, "appliedLimit": 250}, nil), "post-tool")
	gr := replacement(t, g, "updatedToolOutput").(map[string]any)
	if gr["mode"] != "content" || gr["numFiles"] != float64(3) || !strings.Contains(gr["content"].(string), "read-lines") {
		t.Fatalf("grep: %v", gr)
	}
	var names []any
	for i := 0; i < 3000; i++ {
		names = append(names, fmt.Sprintf("/repo/some/deep/path/file%04d.go", i))
	}
	gl := runHook(t, toolPayload("Glob", map[string]any{"pattern": "**"}, map[string]any{"filenames": names, "numFiles": 3000, "truncated": false, "durationMs": 5}, nil), "post-tool")
	glr := replacement(t, gl, "updatedToolOutput").(map[string]any)
	fn := glr["filenames"].([]any)
	if len(fn) != 1 || !strings.Contains(fn[0].(string), "read-lines") || glr["numFiles"] != float64(3000) {
		t.Fatalf("glob must replace the WHOLE filenames array: %v", glr)
	}
	wf := runHook(t, toolPayload("WebFetch", map[string]any{"url": "https://e.com"}, map[string]any{"bytes": 1, "code": 200, "result": plainLog(900), "url": "https://e.com"}, nil), "post-tool")
	wr := replacement(t, wf, "updatedToolOutput").(map[string]any)
	if wr["code"] != float64(200) || !strings.Contains(wr["result"].(string), "read-lines") {
		t.Fatalf("webfetch: %v", wr)
	}
}

func TestClaudeMCPInlineAndPointer(t *testing.T) {
	store, proj := t.TempDir(), t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	// inline (under Claude's own 25k-token limit): the string is the text
	out := runHook(t, toolPayload("mcp__srv__fetch", map[string]any{}, plainLog(900), map[string]any{"mcp_server": "srv"}), "post-tool")
	arr := replacement(t, out, "updatedMCPToolOutput").([]any)
	if txt := arr[0].(map[string]any)["text"].(string); arr[0].(map[string]any)["type"] != "text" || !strings.Contains(txt, "read-lines") {
		t.Fatalf("inline mcp: %v", arr)
	}
	// pointer: Claude swapped a huge result for a 1.6 KB string naming a saved file
	transcript := filepath.Join(proj, "s.jsonl")
	os.WriteFile(transcript, []byte("{}\n"), 0o600)
	dir := filepath.Join(proj, "s1", "tool-results") // the payload's session_id is "s1"
	os.MkdirAll(dir, 0o700)
	full := plainLog(5000)
	saved := filepath.Join(dir, "mcp-srv-fetch-1.txt")
	os.WriteFile(saved, []byte(full), 0o600)
	pointer := "Error: result (" + fmt.Sprint(len(full)) + " chars) exceeds maximum allowed tokens. Output has been saved to " + saved + "\nFormat: text"
	out = runHook(t, toolPayload("mcp__srv__fetch", map[string]any{}, pointer, map[string]any{"transcript_path": transcript}), "post-tool")
	txt := replacement(t, out, "updatedMCPToolOutput").([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(txt, "5000 | ") && !strings.Contains(txt, "line 5000 of") {
		t.Fatalf("the preview must come from the saved file's full text: %.400q", txt)
	}
	if !fullArtifact(t, store, "line 2500 of") {
		t.Fatal("artifact is not the full saved text")
	}
	// a pointer into ANOTHER session's folder of the same project is not trusted either
	other := filepath.Join(proj, "other-sess", "tool-results")
	os.MkdirAll(other, 0o700)
	os.WriteFile(filepath.Join(other, "x.txt"), []byte(full), 0o600)
	foreign := "Error: result (1 chars) exceeds maximum allowed tokens. Output has been saved to " + filepath.Join(other, "x.txt")
	if o := runHook(t, toolPayload("mcp__srv__fetch", map[string]any{}, foreign, map[string]any{"transcript_path": transcript}), "post-tool"); o != "" {
		t.Fatalf("another session's file must pass through: %.200q", o)
	}
	// a big result that merely contains the pointer sentence is content, not a pointer
	doc := plainLog(900) + "Error: result (1 chars) exceeds maximum allowed tokens. Output has been saved to " + saved + "\n"
	o2 := runHook(t, toolPayload("mcp__srv__fetch", map[string]any{}, doc, map[string]any{"transcript_path": transcript}), "post-tool")
	if txt := replacement(t, o2, "updatedMCPToolOutput").([]any)[0].(map[string]any)["text"].(string); !strings.Contains(txt, "line 450 of") && !strings.Contains(txt, "line 1 of") {
		t.Fatalf("a document that quotes the pointer must be compressed as itself: %.300q", txt)
	}
	// a pointer to a file outside the project is not trusted: pass through
	outside := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(outside, []byte(full), 0o600)
	bad := "Error: result (1 chars) exceeds maximum allowed tokens. Output has been saved to " + outside
	if o := runHook(t, toolPayload("mcp__srv__fetch", map[string]any{}, bad, map[string]any{"transcript_path": transcript}), "post-tool"); o != "" {
		t.Fatalf("untrusted pointer must pass through: %.200q", o)
	}
}

func devinOverflow(t *testing.T, body string) string {
	t.Helper()
	d, err := os.MkdirTemp("", "devin-overflows-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	p := filepath.Join(d, "o.txt")
	os.WriteFile(p, []byte(body), 0o600)
	return p
}

func TestDevinNonExecToolsCompressAndNoteOverflow(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	body := plainLog(2000)
	op := devinOverflow(t, body)
	view := "<file-view>\n" + body[:9000] + "\n</file-view>\nfull output at " + op
	resp := map[string]any{"success": true, "output": view, "error": nil, "overflow_path": op}
	for _, tool := range []string{"grep", "glob", "mcp__srv__q", "read"} {
		out := runHook(t, toolPayload(tool, map[string]any{"pattern": "x"}, resp, nil), "post-tool")
		r := replacement(t, out, "updatedToolOutput").(map[string]any)
		o := r["output"].(string)
		if r["success"] != true || r["overflow_path"] != nil || !strings.Contains(o, "may be partial") || !strings.Contains(o, "read-lines") {
			t.Fatalf("%s: %v", tool, r)
		}
	}
	// no overflow, a small view: untouched
	small := map[string]any{"success": true, "output": "hi", "error": nil}
	if o := runHook(t, toolPayload("webfetch", map[string]any{}, small, nil), "post-tool"); o != "" {
		t.Fatalf("small passes through: %q", o)
	}
	// failed tool call: untouched
	bad := map[string]any{"success": false, "output": view, "error": "boom"}
	if o := runHook(t, toolPayload("grep", map[string]any{}, bad, nil), "post-tool"); o != "" {
		t.Fatalf("failed tool passes through: %q", o)
	}
}

func TestDevinExecOverflowCarriesPartialNote(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	body := plainLog(3000)
	op := devinOverflow(t, body)
	out := runHook(t, devinPayload("make", devinWrap(body[:9000]+"\n(output in "+op+")", "0"), map[string]any{"overflow_path": op}), "post-tool")
	if o := devinReplacement(t, out)["output"].(string); !strings.Contains(o, "may be partial") {
		t.Fatalf("exec overflow preview lacks the partial note: %.300q", o)
	}
}

func TestUnknownToolsAndShapesPassThrough(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	for _, c := range []struct {
		tool string
		resp any
	}{
		{"WebSearch", map[string]any{"results": []any{plainLog(900)}}},
		{"Task", map[string]any{"result": plainLog(900)}},
		{"Grep", map[string]any{"weird": plainLog(900)}},
		{"mcp__srv__x", map[string]any{"odd": plainLog(900)}},
		{"Read", map[string]any{"type": "image", "file": map[string]any{"base64": "AAAA"}}},
	} {
		if o := runHook(t, toolPayload(c.tool, map[string]any{}, c.resp, nil), "post-tool"); o != "" {
			t.Errorf("%s must pass through, got %.120q", c.tool, o)
		}
	}
}

func TestReadsOfOurOwnArtifactsAreNeverCompressedAgain(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	art := filepath.Join(compress.Dir(store), "abcd.txt")
	resp := map[string]any{"type": "text", "file": map[string]any{"filePath": art, "content": plainLog(900)}}
	if o := runHook(t, toolPayload("Read", map[string]any{"file_path": art}, resp, nil), "post-tool"); o != "" {
		t.Fatalf("artifact read compressed: %.120q", o)
	}
}

// 10 MB shapes from the spike, start to read-lines in the middle.
func TestTenMBLogAndOneLineJSONReachTheMiddle(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	// (b) minified single-line JSON, ~10 MB
	var jb strings.Builder
	jb.WriteString(`{"meta":{"total":89981,"page":{"n":1}},"items":[`)
	n := 0
	for jb.Len() < 10<<20 {
		if n > 0 {
			jb.WriteByte(',')
		}
		fmt.Fprintf(&jb, `{"id":%d,"name":"item-%d","tags":["a","b"],"nested":{"k":"v"}}`, n, n)
		n++
	}
	jb.WriteString("]}")
	doc := jb.String()
	op := devinOverflow(t, doc)
	view := doc[:20000] + " ... " + op
	start := time.Now()
	out := runHook(t, toolPayload("mcp__srv__dump", map[string]any{}, map[string]any{"success": true, "output": view, "error": nil, "overflow_path": op}, nil), "post-tool")
	took := time.Since(start)
	o := replacement(t, out, "updatedToolOutput").(map[string]any)["output"].(string)
	for _, want := range []string{"JSON object", fmt.Sprintf("array[%d]", n), "items[0]", "Pretty copy", "may be partial"} {
		if !strings.Contains(o, want) {
			t.Fatalf("preview lacks %q:\n%.1500s", want, o)
		}
	}
	if len(o) > 6000 {
		t.Fatalf("preview is %d bytes", len(o))
	}
	var pretty string
	for _, l := range strings.Split(o, "\n") {
		if strings.HasPrefix(l, "Pretty copy") {
			pretty = strings.TrimSpace(l[strings.LastIndex(l, ": ")+2:])
		}
	}
	var buf strings.Builder
	if err := cmdReadLines([]string{pretty, "--from", "50000", "--to", "50003"}, &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Count(buf.String(), "\n") != 4 || !strings.Contains(buf.String(), "50000 | ") {
		t.Fatalf("read-lines in the middle of one-line JSON: %q", buf.String())
	}
	t.Logf("10 MB one-line JSON: %d bytes -> %d bytes in %v", len(doc), len(o), took)
	// (a) 9.5 MB log through Claude Bash persisted output
	proj := t.TempDir()
	transcript := filepath.Join(proj, "s.jsonl")
	os.WriteFile(transcript, []byte("{}\n"), 0o600)
	logText := plainLog(200000)
	spill := filepath.Join(proj, "sess", "tool-results", "b.txt")
	os.MkdirAll(filepath.Dir(spill), 0o700)
	os.WriteFile(spill, []byte(logText), 0o600)
	resp := map[string]any{"stdout": logText[:30000], "stderr": "", "interrupted": false, "isImage": false, "persistedOutputPath": spill, "persistedOutputSize": len(logText)}
	start = time.Now()
	lo := postWith(t, store, resp, transcript)
	t.Logf("%d MB log: -> %d bytes in %v", len(logText)>>20, len(lo), time.Since(start))
	if !strings.Contains(lo, "read-lines") || !fullArtifact(t, store, "line 100000 of") {
		t.Fatalf("log: %.300q", lo)
	}
}

// ADR 54 s8: a small result passes with about 10 ms of hook CPU. CPU time, not
// wall time, so a loaded machine cannot flake it; the bound is a ceiling on
// what the in-process work may cost per call.
func TestSmallResultPassThroughCPUPin(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	payloads := []string{
		statsBashPayload("ls", "a\nb\n"),
		toolPayload("Read", map[string]any{"file_path": "/x"}, map[string]any{"type": "text", "file": map[string]any{"filePath": "/x", "content": "tiny"}}, nil),
		toolPayload("mcp__s__t", map[string]any{}, "small", nil),
		toolPayload("grep", map[string]any{}, map[string]any{"success": true, "output": "x", "error": nil}, nil),
	}
	cpu := func() time.Duration {
		var r syscall.Rusage
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &r)
		return time.Duration(r.Utime.Nano() + r.Stime.Nano())
	}
	runHook(t, payloads[0], "post-tool") // warm: regexps, config
	const rounds = 100
	before := cpu()
	for i := 0; i < rounds; i++ {
		for _, p := range payloads {
			runHook(t, p, "post-tool")
		}
	}
	per := (cpu() - before) / (rounds * time.Duration(len(payloads)))
	t.Logf("small pass-through: %v CPU per call", per)
	if per > 2*time.Millisecond { // measured ~0.15 ms; the ADR budget is 10 ms for the whole call incl. process start
		t.Fatalf("small pass-through costs %v in-process CPU per call, ceiling 2ms", per)
	}
}
