package dashboard

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func scopeGet(t *testing.T, base, path string) scopeState {
	t.Helper()
	var st scopeState
	if err := json.Unmarshal(get(t, base+"/api/scope?path="+url.QueryEscape(path), 200), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func (s scopeState) row(t *testing.T, key string) scopeRow {
	t.Helper()
	for _, r := range s.Rows {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no row %s", key)
	return scopeRow{}
}

func TestScopeShowsEffectiveValueAndSourcePerScope(t *testing.T) {
	srv, root := testServer(t)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	os.MkdirAll(filepath.Join(repo, "sub"), 0o755)
	os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"input_compression":"on","compress_audit":"off"}`), 0o644)
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte(`{"image_compression":"on","compress_audit":"on"}`), 0o644)

	st := scopeGet(t, srv.URL, filepath.Join(repo, "sub")) // a nested dir resolves to the repo
	if r := st.row(t, "input_compression"); r.Global != "on" || r.Project != "unset" || r.Effective != "on" || r.Source != "global" {
		t.Fatalf("text: %+v", r)
	}
	if r := st.row(t, "image_compression"); r.Global != "unset" || r.Project != "on" || r.Effective != "on" || r.Source != "project" {
		t.Fatalf("image: %+v", r)
	}
	if r := st.row(t, "compress_audit"); r.Effective != "off" || r.Source != "global" || !strings.Contains(r.Why, "veto") || r.Class != "gated" {
		t.Fatalf("a global off must veto the project's on, and say so: %+v", r)
	}
	if r := st.row(t, "graph_injection"); r.Effective != "on" || r.Default != "on" || r.Source != "default" {
		t.Fatalf("graph: %+v", r)
	}
	if st.ProjectDir == "" {
		t.Fatal("project dir not resolved from a nested path")
	}
	// No path = global only.
	if r := scopeGet(t, srv.URL, "").row(t, "image_compression"); r.Effective != "off" || r.Project != "unset" {
		t.Fatalf("global-only view: %+v", r)
	}
}

func TestScopePutWritesExactlyOneScope(t *testing.T) {
	srv, root := testServer(t)
	tok := token(t, srv)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	deep := filepath.Join(repo, "a", "b")
	os.MkdirAll(deep, 0o755)
	globalFile := filepath.Join(root, "config.json")
	os.WriteFile(globalFile, []byte(`{"input_compression":"on"}`), 0o644)
	globalBefore, _ := os.ReadFile(globalFile)

	// project write from a nested dir: lands at the repo root, global file byte-identical.
	body := mustJSON(t, scopePutBody{Scope: "project", Path: deep, Key: "input_compression", Value: "off"})
	resp, out := send(t, "PUT", srv.URL+"/api/scope", tok, body)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, out)
	}
	if _, err := os.Stat(filepath.Join(repo, ".ctxoptimize", "config.json")); err != nil {
		t.Fatalf("project file not at the repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(deep, ".ctxoptimize")); err == nil {
		t.Fatal("wrote below the repo root")
	}
	if after, _ := os.ReadFile(globalFile); string(after) != string(globalBefore) {
		t.Fatalf("a project write changed the global file: %s", after)
	}
	var st scopeState
	json.Unmarshal([]byte(out), &st)
	if r := st.row(t, "input_compression"); r.Effective != "off" || r.Source != "project" || r.Global != "on" {
		t.Fatalf("response must be the refreshed view: %+v", r)
	}
	// shunt is stored as compress.shunt_mode; unset removes it.
	send(t, "PUT", srv.URL+"/api/scope", tok, mustJSON(t, scopePutBody{Scope: "project", Path: deep, Key: "shunt", Value: "on"}))
	if b, _ := os.ReadFile(filepath.Join(repo, ".ctxoptimize", "config.json")); !strings.Contains(string(b), "route") {
		t.Fatalf("shunt on: %s", b)
	}
	send(t, "PUT", srv.URL+"/api/scope", tok, mustJSON(t, scopePutBody{Scope: "project", Path: deep, Key: "shunt", Value: "unset"}))
	send(t, "PUT", srv.URL+"/api/scope", tok, mustJSON(t, scopePutBody{Scope: "project", Path: deep, Key: "input_compression", Value: "unset"}))
	if b, _ := os.ReadFile(filepath.Join(repo, ".ctxoptimize", "config.json")); strings.Contains(string(b), "shunt_mode") || strings.Contains(string(b), "input_compression") {
		t.Fatalf("unset must remove the keys: %s", b)
	}
	// global write touches only the global file.
	send(t, "PUT", srv.URL+"/api/scope", tok, mustJSON(t, scopePutBody{Scope: "global", Key: "all", Value: "off"}))
	if b, _ := os.ReadFile(globalFile); !strings.Contains(string(b), "\"all\": \"off\"") || !strings.Contains(string(b), "input_compression") {
		t.Fatalf("global: %s", b)
	}
}

func TestScopePutRejectsBadInputAndNeedsTheToken(t *testing.T) {
	srv, _ := testServer(t)
	tok := token(t, srv)
	for name, body := range map[string]string{
		"unknown key":       `{"scope":"global","key":"bogus","value":"on"}`,
		"bad value":         `{"scope":"global","key":"all","value":"maybe"}`,
		"bad scope":         `{"scope":"galaxy","key":"all","value":"on"}`,
		"project no path":   `{"scope":"project","key":"all","value":"on"}`,
		"project not a dir": `{"scope":"project","path":"/definitely/not/here","key":"all","value":"on"}`,
	} {
		if resp, out := send(t, "PUT", srv.URL+"/api/scope", tok, body); resp.StatusCode != 400 {
			t.Errorf("%s: %d %s", name, resp.StatusCode, out)
		}
	}
	if resp, _ := send(t, "PUT", srv.URL+"/api/scope", "", `{"scope":"global","key":"all","value":"on"}`); resp.StatusCode != 403 {
		t.Errorf("no token: %d", resp.StatusCode)
	}
}

// Editing one key keeps the file's key order and a literal & (no re-sort, no \u0026).
func TestScopePutKeepsKeyOrderAndDoesNotEscapeHTML(t *testing.T) {
	srv, root := testServer(t)
	tok := token(t, srv)
	cfg := filepath.Join(root, "config.json")
	os.WriteFile(cfg, []byte("{\n  \"name\": \"a&b <c>\",\n  \"zeta\": 1,\n  \"compress\": {\"shunt_lines\": 9, \"alpha\": \"x&y\"},\n  \"input_compression\": \"off\"\n}\n"), 0o644)
	for _, kv := range [][2]string{{"image_compression", "on"}, {"shunt", "on"}} {
		resp, out := send(t, "PUT", srv.URL+"/api/scope", tok, mustJSON(t, scopePutBody{Scope: "global", Key: kv[0], Value: kv[1]}))
		if resp.StatusCode != 200 {
			t.Fatalf("%d %s", resp.StatusCode, out)
		}
	}
	got, _ := os.ReadFile(cfg)
	s := string(got)
	if strings.Contains(s, "\\u00") {
		t.Fatalf("HTML-escaped on write:\n%s", s)
	}
	idx := func(sub string) int { return strings.Index(s, sub) }
	if !(idx("\"name\"") < idx("\"zeta\"") && idx("\"zeta\"") < idx("\"compress\"") && idx("\"compress\"") < idx("\"input_compression\"") && idx("\"input_compression\"") < idx("\"image_compression\"")) {
		t.Fatalf("key order changed:\n%s", s)
	}
	if !strings.Contains(s, "a&b <c>") || !strings.Contains(s, "x&y") || !strings.Contains(s, `"shunt_mode": "route"`) {
		t.Fatalf("values lost:\n%s", s)
	}
	var m map[string]any
	if json.Unmarshal(got, &m) != nil {
		t.Fatalf("not valid JSON:\n%s", s)
	}
}

func auditRows(t *testing.T, root string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "audit.ndjson"))
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "\n")
}

// A PUT with the value the file already says writes nothing and logs nothing; a PUT that does
// change one key keeps every key the typed config does not know (review fix 8).
func TestScopePutUnchangedIsANoOpAndUnknownKeysSurvive(t *testing.T) {
	srv, root := testServer(t)
	tok := token(t, srv)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	cases := map[string]struct{ file, path string }{
		"global":  {filepath.Join(root, "config.json"), ""},
		"project": {filepath.Join(repo, ".ctxoptimize", "config.json"), repo},
	}
	for scope, c := range cases {
		hand := "{\"zzz_unknown\":{\"keep\":1},\"input_compression\":true,\"compress\":{\"image_gray_off\":\"30\",\"lines\":10}}"
		os.WriteFile(c.file, []byte(hand), 0o644)
		rows := auditRows(t, root)
		put := func(key, val string) {
			resp, out := send(t, "PUT", srv.URL+"/api/scope", tok, mustJSON(t, scopePutBody{Scope: scope, Path: c.path, Key: key, Value: val}))
			if resp.StatusCode != 200 {
				t.Fatalf("%s: %d %s", scope, resp.StatusCode, out)
			}
		}
		put("input_compression", "on") // JSON true already means on
		put("image_compression", "unset")
		if got, _ := os.ReadFile(c.file); string(got) != hand {
			t.Fatalf("%s: an unchanged value rewrote the file:\n%s", scope, got)
		}
		if auditRows(t, root) != rows {
			t.Fatalf("%s: an unchanged value added an audit row", scope)
		}
		put("image_compression", "on")
		var raw map[string]any
		got, _ := os.ReadFile(c.file)
		if err := json.Unmarshal(got, &raw); err != nil {
			t.Fatal(err)
		}
		comp, _ := raw["compress"].(map[string]any)
		if raw["image_compression"] != "on" || raw["zzz_unknown"] == nil || comp["image_gray_off"] != "30" || comp["lines"] != float64(10) {
			t.Fatalf("%s: a change must keep unknown keys and other settings:\n%s", scope, got)
		}
		if auditRows(t, root) != rows+1 {
			t.Fatalf("%s: a real change is exactly one audit row", scope)
		}
		put("shunt", "on")
		put("shunt", "on")
		if auditRows(t, root) != rows+2 {
			t.Fatalf("%s: shunt on twice is one row", scope)
		}
	}
}
