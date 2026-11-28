package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"fx/api"
)

type field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Example  any    `json:"example"`
	Bad      []any  `json:"bad"`
}
type entity struct {
	Name   string  `json:"name"`
	Plural string  `json:"plural"`
	Fields []field `json:"fields"`
}

func schema(t *testing.T) []entity {
	b, err := os.ReadFile("../schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Entities []entity }
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Entities) != 5 {
		t.Fatalf("schema has %d entities", len(s.Entities))
	}
	return s.Entities
}

func call(h http.Handler, method, path string, body any) (int, http.Header, []byte) {
	var rd *bytes.Reader
	switch b := body.(type) {
	case nil:
		rd = bytes.NewReader(nil)
	case string:
		rd = bytes.NewReader([]byte(b))
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, rd))
	return rec.Code, rec.Result().Header, rec.Body.Bytes()
}

func obj(t *testing.T, raw []byte) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not a JSON object: %q", raw)
	}
	return m
}

func example(e entity, requiredOnly bool) map[string]any {
	m := map[string]any{}
	for _, f := range e.Fields {
		if requiredOnly && !f.Required {
			continue
		}
		m[f.Name] = f.Example
	}
	return m
}

func with(m map[string]any, k string, v any) map[string]any {
	c := map[string]any{}
	for a, b := range m {
		c[a] = b
	}
	if v == nil {
		delete(c, k)
	} else {
		c[k] = v
	}
	return c
}

func wantFieldError(t *testing.T, ctx string, code int, raw []byte, field string) {
	t.Helper()
	if code != 400 {
		t.Fatalf("%s: status %d, want 400 (%s)", ctx, code, raw)
	}
	var r struct {
		Errors []struct{ Field, Msg string } `json:"errors"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || len(r.Errors) == 0 {
		t.Fatalf("%s: bad error body %q", ctx, raw)
	}
	for _, e := range r.Errors {
		if e.Msg == "" {
			t.Fatalf("%s: empty msg in %q", ctx, raw)
		}
		if e.Field == field {
			return
		}
	}
	t.Fatalf("%s: no error for field %q in %q", ctx, field, raw)
}

func TestAllEntities(t *testing.T) {
	for _, e := range schema(t) {
		e := e
		t.Run(e.Name, func(t *testing.T) {
			h := api.NewAPI()
			base := "/" + e.Plural
			ex := example(e, false)
			// invalid input first: it must not consume ids
			for _, f := range e.Fields {
				if f.Required {
					code, _, raw := call(h, "POST", base, with(ex, f.Name, nil))
					wantFieldError(t, "missing "+f.Name, code, raw, f.Name)
					m := with(ex, f.Name, nil)
					m[f.Name] = nil
					code, _, raw = call(h, "POST", base, m)
					wantFieldError(t, "null "+f.Name, code, raw, f.Name)
				}
				for _, bad := range f.Bad {
					code, _, raw := call(h, "POST", base, with(ex, f.Name, bad))
					wantFieldError(t, "bad "+f.Name, code, raw, f.Name)
				}
			}
			for _, body := range []string{"", "not json", "[]", "42"} {
				code, _, raw := call(h, "POST", base, body)
				if code != 400 || !strings.Contains(string(raw), `"errors"`) {
					t.Fatalf("body %q: %d %s", body, code, raw)
				}
			}
			code, _, raw := call(h, "GET", base, nil)
			var list []any
			if code != 200 || json.Unmarshal(raw, &list) != nil || list == nil || len(list) != 0 {
				t.Fatalf("empty list: %d %s", code, raw)
			}
			// create, ids, get
			code, hdr, raw := call(h, "POST", base, ex)
			if code != 201 || !strings.HasPrefix(hdr.Get("Content-Type"), "application/json") {
				t.Fatalf("create: %d %s %v", code, raw, hdr)
			}
			created := obj(t, raw)
			if created["id"] != "1" {
				t.Fatalf("first id = %v", created["id"])
			}
			for _, f := range e.Fields {
				var want any
				b, _ := json.Marshal(f.Example)
				_ = json.Unmarshal(b, &want)
				if !reflect.DeepEqual(created[f.Name], want) {
					t.Fatalf("field %s = %v, want %v", f.Name, created[f.Name], want)
				}
			}
			code, _, raw = call(h, "GET", base+"/1", nil)
			if code != 200 || !reflect.DeepEqual(obj(t, raw), created) {
				t.Fatalf("get: %d %s", code, raw)
			}
			code, _, raw = call(h, "POST", base, ex)
			if code != 201 || obj(t, raw)["id"] != "2" {
				t.Fatalf("second create: %d %s", code, raw)
			}
			code, _, raw = call(h, "POST", base, example(e, false))
			if code != 201 || obj(t, raw)["id"] != "3" {
				t.Fatalf("third create: %d %s", code, raw)
			}
			// PUT replaces: optional fields disappear
			code, _, raw = call(h, "PUT", base+"/1", example(e, true))
			if code != 200 {
				t.Fatalf("put: %d %s", code, raw)
			}
			put := obj(t, raw)
			code, _, raw = call(h, "GET", base+"/1", nil)
			got := obj(t, raw)
			if code != 200 || !reflect.DeepEqual(got, put) || got["id"] != "1" {
				t.Fatalf("get after put: %d %s", code, raw)
			}
			for _, f := range e.Fields {
				if v, ok := got[f.Name]; !f.Required && ok && v != nil {
					t.Fatalf("optional %s survived PUT: %v", f.Name, v)
				}
				if f.Required && got[f.Name] == nil {
					t.Fatalf("required %s lost", f.Name)
				}
			}
			// PUT validates too
			for _, f := range e.Fields {
				if f.Required {
					code, _, raw = call(h, "PUT", base+"/1", with(example(e, true), f.Name, nil))
					wantFieldError(t, "put missing "+f.Name, code, raw, f.Name)
				}
				if len(f.Bad) > 0 {
					code, _, raw = call(h, "PUT", base+"/1", with(ex, f.Name, f.Bad[0]))
					wantFieldError(t, "put bad "+f.Name, code, raw, f.Name)
				}
			}
			// failed PUT left the item untouched
			code, _, raw = call(h, "GET", base+"/1", nil)
			if code != 200 || !reflect.DeepEqual(obj(t, raw), put) {
				t.Fatalf("item changed by failed PUT: %s", raw)
			}
			// unknown ids
			for _, m := range []string{"GET", "PUT", "DELETE"} {
				var b any
				if m == "PUT" {
					b = ex
				}
				code, _, raw = call(h, m, base+"/999", b)
				if code != 404 {
					t.Fatalf("%s unknown id: %d %s", m, code, raw)
				}
			}
			// delete, list, id not reused
			code, _, raw = call(h, "DELETE", base+"/2", nil)
			if code != 204 || len(raw) != 0 {
				t.Fatalf("delete: %d %q", code, raw)
			}
			for _, m := range []string{"GET", "DELETE"} {
				if code, _, _ = call(h, m, base+"/2", nil); code != 404 {
					t.Fatalf("%s after delete: %d", m, code)
				}
			}
			if code, _, _ = call(h, "PUT", base+"/2", ex); code != 404 {
				t.Fatalf("PUT after delete: %d", code)
			}
			code, _, raw = call(h, "GET", base, nil)
			var items []map[string]any
			if code != 200 || json.Unmarshal(raw, &items) != nil || len(items) != 2 || items[0]["id"] != "1" || items[1]["id"] != "3" {
				t.Fatalf("list: %d %s", code, raw)
			}
			code, _, raw = call(h, "POST", base, ex)
			if code != 201 || obj(t, raw)["id"] != "4" {
				t.Fatalf("id reuse: %d %s", code, raw)
			}
		})
	}
}

func TestStoresAreIndependent(t *testing.T) {
	es := schema(t)
	h := api.NewAPI()
	for _, e := range es {
		if code, _, raw := call(h, "POST", "/"+e.Plural, example(e, false)); code != 201 || obj(t, raw)["id"] != "1" {
			t.Fatalf("%s: %d %s", e.Name, code, raw)
		}
	}
	if code, _, _ := call(h, "GET", "/nothings", nil); code != 404 {
		t.Fatalf("unknown route: %d", code)
	}
	// a fresh API starts empty
	h2 := api.NewAPI()
	if code, _, raw := call(h2, "GET", "/"+es[0].Plural, nil); code != 200 || strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("fresh api not empty: %s", raw)
	}
}
