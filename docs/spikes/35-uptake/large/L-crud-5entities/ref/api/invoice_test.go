package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInvoiceFlow(t *testing.T) {
	h := NewAPI()
	body := `{"number": "INV-0001", "order_id": "7", "amount_cents": 4500, "currency": "EUR", "paid": false, "due_days": 30, "memo": "net 30"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/invoices", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/invoices/1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"1"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/invoices/1", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/invoices/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
}

func TestInvoiceInvalid(t *testing.T) {
	h := NewAPI()
	for _, body := range []string{`{}`, `[]`, `not json`, `{"number": true, "order_id": "7", "amount_cents": 4500, "currency": "EUR", "paid": false, "due_days": 30, "memo": "net 30"}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/invoices", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestInvoiceValidate(t *testing.T) {
	v, errs := decodeInvoice(map[string]any{})
	if len(errs) == 0 {
		t.Fatalf("empty object must report missing fields, got %+v", v)
	}
}
