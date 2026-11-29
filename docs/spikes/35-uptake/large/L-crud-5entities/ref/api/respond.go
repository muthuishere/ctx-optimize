package api

import (
	"encoding/json"
	"net/http"
)

// FieldError describes one invalid field.
type FieldError struct {
	Field string `json:"field"`
	Msg   string `json:"msg"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErrors(w http.ResponseWriter, code int, errs []FieldError) {
	writeJSON(w, code, map[string][]FieldError{"errors": errs})
}

func writeNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string][]FieldError{"errors": {{Field: "id", Msg: "not found"}}})
}
