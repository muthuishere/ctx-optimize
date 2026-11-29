package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrderFlow(t *testing.T) {
	h := NewAPI()
	body := `{"customer_id": "c-17", "status": "paid", "total_cents": 4500, "items": 3, "note": "leave at door", "gift": true}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/orders", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/orders/1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"1"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/orders/1", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/orders/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
}

func TestOrderInvalid(t *testing.T) {
	h := NewAPI()
	for _, body := range []string{`{}`, `[]`, `not json`, `{"customer_id": true, "status": "paid", "total_cents": 4500, "items": 3, "note": "leave at door", "gift": true}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/orders", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestOrderValidate(t *testing.T) {
	v, errs := decodeOrder(map[string]any{})
	if len(errs) == 0 {
		t.Fatalf("empty object must report missing fields, got %+v", v)
	}
}
