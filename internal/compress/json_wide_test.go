package compress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Fixtures for ADR 2026-11-28-json-outline-wider, built in code (deterministic, no binary blobs).

func prettyAPI(n int) string { // ~2 MB pretty API response
	var b strings.Builder
	b.WriteString(`{"total":` + strconv.Itoa(n) + `,"page":{"next":"/v1/items?page=2","size":100},"data":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":%d,"name":"item-%d","owner":{"login":"u%d","site_admin":false},"tags":["a","b"],"body":%q}`, i, i, i%97, strings.Repeat("lorem ipsum ", 8))
	}
	b.WriteString(`]}`)
	var p bytes.Buffer
	json.Indent(&p, []byte(b.String()), "", "  ")
	return p.String() + "\n"
}

func kubectlJSON(n int) string {
	var b strings.Builder
	b.WriteString(`{"apiVersion":"v1","kind":"List","items":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"web-%d","namespace":"default","labels":{"app":"web"}},"spec":{"containers":[{"name":"web","image":"nginx:1.27"}]},"status":{"phase":"Running","podIP":"10.0.0.%d"}}`, i, i%250)
	}
	b.WriteString(`],"metadata":{"resourceVersion":""}}`)
	var p bytes.Buffer
	json.Indent(&p, []byte(b.String()), "", "    ")
	return p.String() + "\n"
}

func ndjsonLog(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		switch {
		case i%1000 == 500:
			fmt.Fprintf(&b, `{"ts":"2026-11-28T00:00:%02dZ","level":"error","msg":"db timeout %d","error":{"code":"ETIMEDOUT"}}`+"\n", i%60, i)
		case i%5000 == 77:
			fmt.Fprintf(&b, `{"ts":"2026-11-28T00:00:%02dZ","level":"info","msg":"GET /x","status":503}`+"\n", i%60)
		default:
			fmt.Fprintf(&b, `{"ts":"2026-11-28T00:00:%02dZ","level":"info","msg":"ok %d","status":200,"dur_ms":%d}`+"\n", i%60, i, i%37)
		}
	}
	return b.String()
}

var outlineLine = regexp.MustCompile(`^  L(\d+) (?:\[\]\.)?([^:]+): `)
var recordLine = regexp.MustCompile(`^(\d+) \| (.*)$`)

// checkReadLines proves every line number the preview prints reaches the
// right line of the original through read-lines (Open + Range).
func checkReadLines(t *testing.T, root string, d Outcome, orig string) int {
	t.Helper()
	text, err := Open(root, d.Artifact)
	if err != nil || text != orig {
		t.Fatalf("original not saved exactly: %v", err)
	}
	checked := 0
	for _, l := range strings.Split(d.Out, "\n") {
		if m := outlineLine.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			got, err := Range(text, n, n)
			parts := strings.Split(m[2], ".")
			key := parts[len(parts)-1]
			if err != nil || !(strings.Contains(got, `"`+key+`"`) || key == "[] ") {
				t.Errorf("outline %q -> line %d is %q", l, n, got)
			}
			checked++
		}
		if m := recordLine.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			got, _ := Range(text, n, n)
			want := strings.TrimSuffix(m[2], "…")
			if !strings.Contains(got, want) {
				t.Errorf("record L%d: %q not in %q", n, want, got)
			}
			checked++
		}
	}
	return checked
}

func contentCount(out string) int {
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if outlineLine.MatchString(l) || recordLine.MatchString(l) {
			n++
		}
	}
	return n
}

func TestPrettyJSONOutlineMapsToOriginalLines(t *testing.T) {
	for name, doc := range map[string]string{"api-2mb": prettyAPI(7200), "kubectl": kubectlJSON(300)} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			d := Decide(root, Input{Text: doc}, Options{}, 0)
			if !d.Changed || !strings.Contains(d.Out, "JSON object") || !strings.Contains(d.Out, "Lnn = line in the original") {
				t.Fatalf("no outline: %s %.300s", d.Reason, d.Out)
			}
			if n := checkReadLines(t, root, d, doc); n < 5 {
				t.Fatalf("only %d line refs checked:\n%s", n, d.Out)
			}
			if strings.Count(d.Out, "\n") > 100 {
				t.Errorf("over budget: %d lines", strings.Count(d.Out, "\n"))
			}
			if d2 := Decide(root, Input{Text: doc}, Options{}, 0); d2.Out != d.Out {
				t.Error("not deterministic")
			}
		})
	}
	if len(prettyAPI(7200)) < 2<<20 {
		t.Fatalf("api fixture is %d bytes, want >= 2 MB", len(prettyAPI(7200)))
	}
	d := Decide(t.TempDir(), Input{Text: kubectlJSON(300)}, Options{}, 0)
	for _, want := range []string{"L2 apiVersion: string", "items: array[300] of object{apiVersion, kind, metadata, spec, status}", "items[1] L"} {
		if !strings.Contains(d.Out, want) {
			t.Errorf("kubectl outline lacks %q:\n%s", want, d.Out)
		}
	}
}

func TestNDJSONPreviewKeysEndsAndErrors(t *testing.T) {
	root := t.TempDir()
	doc := ndjsonLog(50000)
	d := Decide(root, Input{Text: doc}, Options{}, 0)
	if !d.Changed || !strings.Contains(d.Out, "\nNDJSON: 50000 records") {
		t.Fatalf("no NDJSON preview: %s %.300s", d.Reason, d.Out)
	}
	for _, want := range []string{"ts: string (50000/50000)", "status: number (49950/50000)", "error: object (50/50000)",
		"dur_ms: number", "1 | {", "50000 | {", "501 | {", "78 | {", "error-ish records:", "--from 78 "} {
		if !strings.Contains(d.Out, want) {
			t.Errorf("lacks %q:\n%s", want, d.Out)
		}
	}
	if !strings.HasPrefix(d.Out, "Original: ") || !strings.Contains(strings.SplitN(d.Out, "\n", 3)[1], "read-lines") {
		t.Errorf("the pointer must come first (Claude shows only the first ~2 KB of a persisted result):\n%.300s", d.Out)
	}
	if n := contentCount(d.Out); n > 100 {
		t.Errorf("record lines over budget: %d", n)
	}
	checkReadLines(t, root, d, doc)
	// a few errors: all listed, no "more" marker
	small := ndjsonLog(3000)
	ds := Decide(t.TempDir(), Input{Text: small}, Options{}, 0)
	if strings.Contains(ds.Out, "more error-ish") || !strings.Contains(ds.Out, "2501 | ") {
		t.Errorf("small log:\n%s", ds.Out)
	}
}

func TestJSONFallbacks(t *testing.T) {
	for name, doc := range map[string]string{
		"near-json":   strings.Replace(prettyAPI(300), `"total"`, `total`, 1),
		"truncated":   prettyAPI(300)[:40000],
		"header+json": "HTTP/1.1 200 OK\ncontent-type: application/json\n\n" + prettyAPI(300),
		"mostly-text": strings.Repeat("plain log line here\n{\"a\":1}\n", 2000),
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			d := Decide(root, Input{Text: doc}, Options{}, 0)
			if !d.Changed || strings.Contains(d.Out, "JSON object") || strings.HasPrefix(d.Out, "NDJSON") {
				t.Fatalf("must fall back to the line preview: %s %.300s", d.Reason, d.Out)
			}
			checkReadLines(t, root, d, doc)
		})
	}
}

func BenchmarkDecidePrettyJSON2MB(b *testing.B) {
	doc := prettyAPI(7200)
	root := b.TempDir()
	for i := 0; i < b.N; i++ {
		Decide(root, Input{Text: doc}, Options{}, 0)
	}
}

func BenchmarkDecideOneLineJSON10MB(b *testing.B) {
	doc := oneLineJSON(170000)
	root := b.TempDir()
	b.SetBytes(int64(len(doc)))
	for i := 0; i < b.N; i++ {
		Decide(root, Input{Text: doc}, Options{}, 0)
	}
}

func BenchmarkDecideNDJSON500k(b *testing.B) {
	doc := ndjsonLog(500000)
	root := b.TempDir()
	b.SetBytes(int64(len(doc)))
	for i := 0; i < b.N; i++ {
		Decide(root, Input{Text: doc}, Options{}, 0)
	}
}

func BenchmarkDecideSmall(b *testing.B) {
	doc := strings.Repeat("row a b c\n", 400)
	root := b.TempDir()
	for i := 0; i < b.N; i++ {
		Decide(root, Input{Text: doc}, Options{}, 0)
	}
}
