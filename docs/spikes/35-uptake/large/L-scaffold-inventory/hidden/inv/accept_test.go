package inv_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fx/inv"
)

type zzResp struct {
	code int
	hdr  http.Header
	raw  string
	m    map[string]any
}

func zzDo(h http.Handler, method, path, body string, hdr ...string) zzResp {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	r := zzResp{code: rec.Code, hdr: rec.Header(), raw: rec.Body.String()}
	_ = json.Unmarshal(rec.Body.Bytes(), &r.m)
	return r
}

func zzPost(t *testing.T, h http.Handler, sku, name string, qty int) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"sku": sku, "name": name, "qty": qty, "price_cents": 100})
	r := zzDo(h, "POST", "/items", string(body))
	if r.code != 201 {
		t.Fatalf("seed %s: status %d %s", sku, r.code, r.raw)
	}
	id, _ := r.m["id"].(string)
	if id == "" {
		t.Fatalf("seed %s: no id in %s", sku, r.raw)
	}
	return id
}

func zzSkus(t *testing.T, r zzResp) []string {
	t.Helper()
	if r.code != 200 {
		t.Fatalf("list status %d %s", r.code, r.raw)
	}
	arr, ok := r.m["items"].([]any)
	if !ok {
		t.Fatalf("items is not an array: %s", r.raw)
	}
	out := []string{}
	for _, e := range arr {
		out = append(out, e.(map[string]any)["sku"].(string))
	}
	return out
}

func TestZZValidationAndCreate(t *testing.T) {
	long41 := strings.Repeat("n", 41)
	long40 := strings.Repeat("n", 40)
	cases := []struct {
		name  string
		body  string
		code  int
		field string
	}{
		{"valid", `{"sku":"ABC-123","name":"Widget","qty":5,"price_cents":250}`, 201, ""},
		{"valid zero", `{"sku":"ZZZ-000","name":"Z","qty":0,"price_cents":0}`, 201, ""},
		{"name 40", `{"sku":"AAA-111","name":"` + long40 + `","qty":1,"price_cents":1}`, 201, ""},
		{"name 41", `{"sku":"AAA-112","name":"` + long41 + `","qty":1,"price_cents":1}`, 422, "name"},
		{"empty name", `{"sku":"AAA-113","name":"","qty":1,"price_cents":1}`, 422, "name"},
		{"lowercase sku", `{"sku":"abc-123","name":"x","qty":1,"price_cents":1}`, 422, "sku"},
		{"short sku", `{"sku":"AB-123","name":"x","qty":1,"price_cents":1}`, 422, "sku"},
		{"sku trailing", `{"sku":"ABC-1234","name":"x","qty":1,"price_cents":1}`, 422, "sku"},
		{"sku missing", `{"name":"x","qty":1,"price_cents":1}`, 422, "sku"},
		{"negative qty", `{"sku":"BBB-222","name":"x","qty":-1,"price_cents":1}`, 422, "qty"},
		{"negative price", `{"sku":"BBB-223","name":"x","qty":1,"price_cents":-5}`, 422, "price_cents"},
		{"first failure sku wins", `{"sku":"x","name":"","qty":-1,"price_cents":-1}`, 422, "sku"},
		{"name before qty", `{"sku":"CCC-333","name":"","qty":-1,"price_cents":1}`, 422, "name"},
		{"malformed json", `{"sku":`, 400, ""},
		{"wrong type", `{"sku":"CCC-334","name":"x","qty":"many","price_cents":1}`, 400, ""},
	}
	h := inv.NewServer(inv.Config{})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := zzDo(h, "POST", "/items", c.body)
			if r.code != c.code {
				t.Fatalf("status %d, want %d: %s", r.code, c.code, r.raw)
			}
			if ct := r.hdr.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("content-type %q", ct)
			}
			if c.code == 201 {
				for _, k := range []string{"id", "sku", "name"} {
					if s, _ := r.m[k].(string); s == "" {
						t.Fatalf("missing %s in %s", k, r.raw)
					}
				}
			} else {
				if s, _ := r.m["error"].(string); s == "" {
					t.Fatalf("missing error message: %s", r.raw)
				}
				f, _ := r.m["field"].(string)
				if f != c.field {
					t.Fatalf("field %q, want %q", f, c.field)
				}
			}
		})
	}
}

func TestZZDuplicateAndLimit(t *testing.T) {
	h := inv.NewServer(inv.Config{MaxItems: 2})
	id := zzPost(t, h, "AAA-001", "a", 1)
	if r := zzDo(h, "POST", "/items", `{"sku":"AAA-001","name":"again"}`); r.code != 409 {
		t.Fatalf("dup status %d", r.code)
	}
	zzPost(t, h, "BBB-002", "b", 1)
	if r := zzDo(h, "POST", "/items", `{"sku":"CCC-003","name":"c"}`); r.code != 403 {
		t.Fatalf("limit status %d %s", r.code, r.raw)
	}
	// duplicate is reported before the limit
	if r := zzDo(h, "POST", "/items", `{"sku":"AAA-001","name":"again"}`); r.code != 409 {
		t.Fatalf("dup at limit status %d", r.code)
	}
	// validation before the limit
	if r := zzDo(h, "POST", "/items", `{"sku":"nope","name":"c"}`); r.code != 422 {
		t.Fatalf("validation at limit status %d", r.code)
	}
	if r := zzDo(h, "DELETE", "/items/"+id, ""); r.code != 204 || r.raw != "" {
		t.Fatalf("delete status %d body %q", r.code, r.raw)
	}
	zzPost(t, h, "CCC-003", "c", 1)
}

func TestZZListFilterSortLimit(t *testing.T) {
	h := inv.NewServer(inv.Config{})
	if r := zzDo(h, "GET", "/items", ""); !strings.Contains(strings.ReplaceAll(r.raw, " ", ""), `"items":[]`) {
		t.Fatalf("empty list body: %s", r.raw)
	}
	zzPost(t, h, "CCC-003", "c", 10)
	zzPost(t, h, "AAA-001", "a", 0)
	zzPost(t, h, "EEE-005", "e", 7)
	zzPost(t, h, "BBB-002", "b", 3)
	zzPost(t, h, "DDD-004", "d", 5)
	cases := []struct {
		query string
		want  string
		code  int
	}{
		{"", "AAA-001,BBB-002,CCC-003,DDD-004,EEE-005", 200},
		{"?min_qty=5", "CCC-003,DDD-004,EEE-005", 200},
		{"?min_qty=5&limit=2", "CCC-003,DDD-004", 200},
		{"?limit=3", "AAA-001,BBB-002,CCC-003", 200},
		{"?min_qty=100", "", 200},
		{"?min_qty=abc", "", 400},
		{"?min_qty=-1", "", 400},
		{"?limit=0", "", 400},
		{"?limit=x", "", 400},
	}
	for _, c := range cases {
		r := zzDo(h, "GET", "/items"+c.query, "")
		if r.code != c.code {
			t.Errorf("%q: status %d, want %d", c.query, r.code, c.code)
			continue
		}
		if c.code == 200 {
			if got := strings.Join(zzSkus(t, r), ","); got != c.want {
				t.Errorf("%q: skus %s, want %s", c.query, got, c.want)
			}
		}
	}
}

func TestZZGetPutDelete(t *testing.T) {
	h := inv.NewServer(inv.Config{})
	id := zzPost(t, h, "AAA-001", "a", 4)
	other := zzPost(t, h, "BBB-002", "b", 4)
	if r := zzDo(h, "GET", "/items/"+id, ""); r.code != 200 || r.m["sku"] != "AAA-001" || r.m["qty"] != float64(4) || r.m["id"] != id {
		t.Fatalf("get: %d %s", r.code, r.raw)
	}
	if r := zzDo(h, "GET", "/items/unknown", ""); r.code != 404 {
		t.Fatalf("get unknown: %d", r.code)
	}
	if r := zzDo(h, "PUT", "/items/"+id, `{"sku":"AAA-001","name":"renamed","qty":9,"price_cents":7}`); r.code != 200 || r.m["name"] != "renamed" || r.m["qty"] != float64(9) || r.m["id"] != id {
		t.Fatalf("put same sku: %d %s", r.code, r.raw)
	}
	if r := zzDo(h, "PUT", "/items/"+id, `{"sku":"BBB-002","name":"x"}`); r.code != 409 {
		t.Fatalf("put taken sku: %d", r.code)
	}
	if r := zzDo(h, "PUT", "/items/"+id, `{"sku":"nope","name":"x"}`); r.code != 422 || r.m["field"] != "sku" {
		t.Fatalf("put invalid: %d %s", r.code, r.raw)
	}
	if r := zzDo(h, "PUT", "/items/"+id, `{"sku":"ZZZ-999","name":"moved"}`); r.code != 200 || r.m["sku"] != "ZZZ-999" {
		t.Fatalf("put new sku: %d %s", r.code, r.raw)
	}
	if r := zzDo(h, "POST", "/items", `{"sku":"AAA-001","name":"reuse"}`); r.code != 201 {
		t.Fatalf("old sku should be free: %d %s", r.code, r.raw)
	}
	if r := zzDo(h, "PUT", "/items/missing", `{"sku":"QQQ-111","name":"x"}`); r.code != 404 {
		t.Fatalf("put unknown: %d", r.code)
	}
	if r := zzDo(h, "DELETE", "/items/"+other, ""); r.code != 204 {
		t.Fatalf("delete: %d", r.code)
	}
	if r := zzDo(h, "DELETE", "/items/"+other, ""); r.code != 404 {
		t.Fatalf("delete again: %d", r.code)
	}
	if r := zzDo(h, "GET", "/items/"+other, ""); r.code != 404 {
		t.Fatalf("get deleted: %d", r.code)
	}
}

func TestZZAdjust(t *testing.T) {
	h := inv.NewServer(inv.Config{})
	id := zzPost(t, h, "AAA-001", "a", 5)
	steps := []struct {
		body string
		code int
		qty  float64
	}{
		{`{"delta":3}`, 200, 8},
		{`{"delta":-8}`, 200, 0},
		{`{"delta":-1}`, 409, 0},
		{`{"delta":2}`, 200, 2},
		{`{"delta":-3}`, 409, 2},
		{`{"delta":0}`, 200, 2},
		{`{"delta":"x"}`, 400, 2},
	}
	for _, s := range steps {
		r := zzDo(h, "POST", "/items/"+id+"/adjust", s.body)
		if r.code != s.code {
			t.Fatalf("%s: status %d want %d (%s)", s.body, r.code, s.code, r.raw)
		}
		if g := zzDo(h, "GET", "/items/"+id, ""); g.m["qty"] != s.qty {
			t.Fatalf("%s: qty %v want %v", s.body, g.m["qty"], s.qty)
		}
	}
	if r := zzDo(h, "POST", "/items/ghost/adjust", `{"delta":1}`); r.code != 404 {
		t.Fatalf("adjust unknown: %d", r.code)
	}
}

func TestZZMiddlewareAndHealth(t *testing.T) {
	h := inv.NewServer(inv.Config{})
	r := zzDo(h, "GET", "/healthz", "", "X-Request-ID", "req-42")
	if r.code != 200 || r.m["status"] != "ok" || r.hdr.Get("X-Request-ID") != "req-42" {
		t.Fatalf("healthz: %d %s id=%q", r.code, r.raw, r.hdr.Get("X-Request-ID"))
	}
	a := zzDo(h, "GET", "/items/none", "")
	b := zzDo(h, "GET", "/items/none", "")
	if a.code != 404 || a.hdr.Get("X-Request-ID") == "" || a.hdr.Get("X-Request-ID") == b.hdr.Get("X-Request-ID") {
		t.Fatalf("generated ids on 404: %q %q", a.hdr.Get("X-Request-ID"), b.hdr.Get("X-Request-ID"))
	}
	if r := zzDo(h, "POST", "/items", `{`, "X-Request-ID", "e1"); r.hdr.Get("X-Request-ID") != "e1" {
		t.Fatalf("id not echoed on error")
	}
}

func TestZZIndependentServers(t *testing.T) {
	a := inv.NewServer(inv.Config{})
	b := inv.NewServer(inv.Config{})
	zzPost(t, a, "AAA-001", "a", 1)
	if got := zzSkus(t, zzDo(b, "GET", "/items", "")); len(got) != 0 {
		t.Fatalf("servers share state: %v", got)
	}
	zzPost(t, b, "AAA-001", "a", 1)
}
