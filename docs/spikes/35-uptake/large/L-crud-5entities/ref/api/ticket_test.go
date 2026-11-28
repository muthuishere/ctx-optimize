package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTicketFlow(t *testing.T) {
	h := NewAPI()
	body := `{"title": "Login fails", "severity": "high", "reporter": "bob", "assignee": "carol", "points": 5, "open": true}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/tickets", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/tickets/1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"1"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/tickets/1", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/tickets/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
}

func TestTicketInvalid(t *testing.T) {
	h := NewAPI()
	for _, body := range []string{`{}`, `[]`, `not json`, `{"title": true, "severity": "high", "reporter": "bob", "assignee": "carol", "points": 5, "open": true}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/tickets", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestTicketValidate(t *testing.T) {
	v, errs := decodeTicket(map[string]any{})
	if len(errs) == 0 {
		t.Fatalf("empty object must report missing fields, got %+v", v)
	}
}
