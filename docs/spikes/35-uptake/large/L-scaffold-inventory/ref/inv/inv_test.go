package inv

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func call(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeItem(t *testing.T, rec *httptest.ResponseRecorder) Item {
	t.Helper()
	var it Item
	if err := json.Unmarshal(rec.Body.Bytes(), &it); err != nil {
		t.Fatalf("decode item: %v (%s)", err, rec.Body.String())
	}
	return it
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name  string
		in    itemInput
		field string
	}{
		{"ok", itemInput{"ABC-123", "w", 1, 1}, ""},
		{"bad sku lower", itemInput{"abc-123", "w", 1, 1}, "sku"},
		{"bad sku short", itemInput{"AB-123", "w", 1, 1}, "sku"},
		{"empty name", itemInput{"ABC-123", "", 1, 1}, "name"},
		{"long name", itemInput{"ABC-123", strings.Repeat("x", 41), 1, 1}, "name"},
		{"max name", itemInput{"ABC-123", strings.Repeat("x", 40), 1, 1}, ""},
		{"rune name", itemInput{"ABC-123", strings.Repeat("é", 40), 1, 1}, ""},
		{"neg qty", itemInput{"ABC-123", "w", -1, 1}, "qty"},
		{"neg price", itemInput{"ABC-123", "w", 1, -1}, "price_cents"},
		{"first failure wins", itemInput{"bad", "", -1, -1}, "sku"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fe := validate(c.in)
			got := ""
			if fe != nil {
				got = fe.Field
			}
			if got != c.field {
				t.Fatalf("field = %q, want %q", got, c.field)
			}
		})
	}
}

func TestStoreLifecycle(t *testing.T) {
	s := newStore(Config{MaxItems: 2})
	a, err := s.create(itemInput{"AAA-001", "a", 3, 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.create(itemInput{"AAA-001", "dup", 1, 1}); err != errDuplicate {
		t.Fatalf("want duplicate, got %v", err)
	}
	if _, err := s.create(itemInput{"BBB-002", "b", 5, 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.create(itemInput{"CCC-003", "c", 1, 1}); err != errFull {
		t.Fatalf("want full, got %v", err)
	}
	if err := s.remove(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.create(itemInput{"CCC-003", "c", 1, 1}); err != nil {
		t.Fatalf("slot should be free: %v", err)
	}
	if _, err := s.get(a.ID); err != errNotFound {
		t.Fatalf("want not found, got %v", err)
	}
	if got := s.list(0, 0); len(got) != 2 || got[0].SKU != "BBB-002" {
		t.Fatalf("list = %+v", got)
	}
	if got := s.list(2, 0); len(got) != 1 || got[0].SKU != "BBB-002" {
		t.Fatalf("min_qty list = %+v", got)
	}
	if got := s.list(0, 1); len(got) != 1 {
		t.Fatalf("limit list = %+v", got)
	}
}

func TestStoreReplaceAndAdjust(t *testing.T) {
	s := newStore(Config{})
	a, _ := s.create(itemInput{"AAA-001", "a", 3, 10})
	b, _ := s.create(itemInput{"BBB-002", "b", 3, 10})
	if _, err := s.replace(b.ID, itemInput{"AAA-001", "b", 1, 1}); err != errDuplicate {
		t.Fatalf("want duplicate, got %v", err)
	}
	if got, err := s.replace(a.ID, itemInput{"AAA-001", "renamed", 9, 1}); err != nil || got.Name != "renamed" || got.ID != a.ID {
		t.Fatalf("replace = %+v, %v", got, err)
	}
	if got, err := s.replace(a.ID, itemInput{"ZZZ-009", "z", 1, 1}); err != nil || got.SKU != "ZZZ-009" {
		t.Fatalf("sku change = %+v, %v", got, err)
	}
	if _, err := s.create(itemInput{"AAA-001", "again", 1, 1}); err != nil {
		t.Fatalf("old sku should be free: %v", err)
	}
	if _, err := s.adjust(b.ID, -4); err != errNegative {
		t.Fatalf("want negative, got %v", err)
	}
	if got, err := s.adjust(b.ID, -3); err != nil || got.Qty != 0 {
		t.Fatalf("adjust = %+v, %v", got, err)
	}
	if _, err := s.adjust("nope", 1); err != errNotFound {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestHTTPFlow(t *testing.T) {
	h := NewServer(Config{})
	rec := call(t, h, "POST", "/items", `{"sku":"ABC-123","name":"Widget","qty":5,"price_cents":250}`)
	if rec.Code != 201 {
		t.Fatalf("create status %d", rec.Code)
	}
	it := decodeItem(t, rec)
	if it.ID == "" || it.SKU != "ABC-123" {
		t.Fatalf("item = %+v", it)
	}
	if rec := call(t, h, "POST", "/items/"+it.ID+"/adjust", `{"delta":-2}`); rec.Code != 200 || decodeItem(t, rec).Qty != 3 {
		t.Fatalf("adjust: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, h, "POST", "/items/"+it.ID+"/adjust", `{"delta":-9}`); rec.Code != 409 {
		t.Fatalf("negative adjust status %d", rec.Code)
	}
	if rec := call(t, h, "GET", "/items/"+it.ID, ""); rec.Code != 200 || decodeItem(t, rec).Qty != 3 {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, h, "DELETE", "/items/"+it.ID, ""); rec.Code != 204 || rec.Body.Len() != 0 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := call(t, h, "GET", "/items/"+it.ID, ""); rec.Code != 404 {
		t.Fatalf("get after delete: %d", rec.Code)
	}
}

func TestHTTPErrors(t *testing.T) {
	h := NewServer(Config{MaxItems: 1})
	cases := []struct {
		method, path, body string
		code               int
		field              string
	}{
		{"POST", "/items", `{`, 400, ""},
		{"POST", "/items", `{"sku":"bad","name":"x"}`, 422, "sku"},
		{"POST", "/items", `{"sku":"ABC-123","name":"","qty":1}`, 422, "name"},
		{"POST", "/items", `{"sku":"ABC-123","name":"x","qty":-1}`, 422, "qty"},
		{"POST", "/items", `{"sku":"ABC-123","name":"x","qty":1,"price_cents":-1}`, 422, "price_cents"},
		{"POST", "/items", `{"sku":"ABC-123","name":"x"}`, 201, ""},
		{"POST", "/items", `{"sku":"ABC-123","name":"x"}`, 409, ""},
		{"POST", "/items", `{"sku":"DEF-456","name":"x"}`, 403, ""},
		{"GET", "/items?min_qty=x", "", 400, ""},
		{"GET", "/items?min_qty=-1", "", 400, ""},
		{"GET", "/items?limit=0", "", 400, ""},
		{"GET", "/items/none", "", 404, ""},
		{"PUT", "/items/none", `{"sku":"ABC-123","name":"x"}`, 404, ""},
		{"DELETE", "/items/none", "", 404, ""},
		{"POST", "/items/none/adjust", `{"delta":1}`, 404, ""},
		{"POST", "/items/none/adjust", `nope`, 400, ""},
	}
	for _, c := range cases {
		rec := call(t, h, c.method, c.path, c.body)
		if rec.Code != c.code {
			t.Errorf("%s %s %s: status %d, want %d (%s)", c.method, c.path, c.body, rec.Code, c.code, rec.Body.String())
			continue
		}
		if c.code >= 400 {
			var e apiError
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error == "" || e.Field != c.field {
				t.Errorf("%s %s: bad error body %s", c.method, c.path, rec.Body.String())
			}
		}
	}
}

func TestRequestID(t *testing.T) {
	h := NewServer(Config{})
	req := httptest.NewRequest("GET", "/healthz", nil)
	req.Header.Set("X-Request-ID", "abc")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("X-Request-ID") != "abc" {
		t.Fatalf("not echoed: %q", rec.Header().Get("X-Request-ID"))
	}
	a := call(t, h, "GET", "/nope", "").Header().Get("X-Request-ID")
	b := call(t, h, "GET", "/nope", "").Header().Get("X-Request-ID")
	if a == "" || a == b {
		t.Fatalf("generated ids %q %q", a, b)
	}
}

func TestListSortedConcurrent(t *testing.T) {
	h := NewServer(Config{})
	skus := []string{"CCC-003", "AAA-001", "BBB-002", "EEE-005", "DDD-004"}
	var wg sync.WaitGroup
	for _, s := range skus {
		wg.Add(1)
		go func(s string) {
			defer wg.Done()
			body, _ := json.Marshal(itemInput{SKU: s, Name: "n", Qty: 1})
			call(t, h, "POST", "/items", string(bytes.TrimSpace(body)))
		}(s)
	}
	wg.Wait()
	rec := call(t, h, "GET", "/items", "")
	var out listResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Items) != 5 {
		t.Fatalf("list: %v %s", err, rec.Body.String())
	}
	for i := 1; i < len(out.Items); i++ {
		if out.Items[i-1].SKU >= out.Items[i].SKU {
			t.Fatalf("not sorted: %+v", out.Items)
		}
	}
}

func TestEmptyListIsArray(t *testing.T) {
	rec := call(t, NewServer(Config{}), "GET", "/items", "")
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
