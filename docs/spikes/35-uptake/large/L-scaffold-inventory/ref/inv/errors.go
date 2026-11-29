package inv

import (
	"encoding/json"
	"errors"
	"net/http"
)

var (
	errNotFound  = errors.New("item not found")
	errDuplicate = errors.New("sku already exists")
	errFull      = errors.New("inventory is full")
	errNegative  = errors.New("quantity would become negative")
)

type apiError struct {
	Error string `json:"error"`
	Field string `json:"field,omitempty"`
}

type fieldError struct {
	Field string
	Msg   string
}

func (e *fieldError) Error() string { return e.Field + ": " + e.Msg }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg, field string) {
	writeJSON(w, status, apiError{Error: msg, Field: field})
}

// writeStoreErr maps store errors to HTTP statuses.
func writeStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, err.Error(), "")
	case errors.Is(err, errDuplicate), errors.Is(err, errNegative):
		writeErr(w, http.StatusConflict, err.Error(), "")
	case errors.Is(err, errFull):
		writeErr(w, http.StatusForbidden, err.Error(), "")
	default:
		writeErr(w, http.StatusInternalServerError, err.Error(), "")
	}
}
