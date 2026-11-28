package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProductFlow(t *testing.T) {
	h := NewAPI()
	body := `{"sku": "SKU-100", "title": "Steel hammer", "price_cents": 1999, "stock": 25, "category": "tools", "published": false}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/products", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/products/1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"1"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/products/1", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/products/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
}

func TestProductInvalid(t *testing.T) {
	h := NewAPI()
	for _, body := range []string{`{}`, `[]`, `not json`, `{"sku": true, "title": "Steel hammer", "price_cents": 1999, "stock": 25, "category": "tools", "published": false}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/products", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestProductValidate(t *testing.T) {
	v, errs := decodeProduct(map[string]any{})
	if len(errs) == 0 {
		t.Fatalf("empty object must report missing fields, got %+v", v)
	}
}
