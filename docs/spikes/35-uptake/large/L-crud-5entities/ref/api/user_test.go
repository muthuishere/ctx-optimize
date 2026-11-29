package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUserFlow(t *testing.T) {
	h := NewAPI()
	body := `{"email": "ann@example.com", "name": "Ann Lee", "age": 34, "role": "member", "active": true, "bio": "hello there"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/users", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/users/1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"1"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/users/1", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/users/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
}

func TestUserInvalid(t *testing.T) {
	h := NewAPI()
	for _, body := range []string{`{}`, `[]`, `not json`, `{"email": true, "name": "Ann Lee", "age": 34, "role": "member", "active": true, "bio": "hello there"}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/users", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestUserValidate(t *testing.T) {
	v, errs := decodeUser(map[string]any{})
	if len(errs) == 0 {
		t.Fatalf("empty object must report missing fields, got %+v", v)
	}
}
