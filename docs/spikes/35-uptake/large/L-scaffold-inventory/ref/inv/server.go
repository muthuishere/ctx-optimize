// Package inv implements an in-memory HTTP inventory service.
package inv

import "net/http"

// NewServer returns a handler serving the inventory API with its own store.
func NewServer(cfg Config) http.Handler {
	h := &handlers{st: newStore(cfg)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.health)
	mux.HandleFunc("POST /items", h.create)
	mux.HandleFunc("GET /items", h.list)
	mux.HandleFunc("GET /items/{id}", h.get)
	mux.HandleFunc("PUT /items/{id}", h.replace)
	mux.HandleFunc("DELETE /items/{id}", h.remove)
	mux.HandleFunc("POST /items/{id}/adjust", h.adjust)
	return withRequestID(withRecover(mux))
}
