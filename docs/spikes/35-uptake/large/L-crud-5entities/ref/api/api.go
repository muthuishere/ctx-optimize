// Package api implements an in-memory CRUD HTTP API for the entities in schema.json.
package api

import "net/http"

// NewAPI returns a fresh handler with empty stores.
func NewAPI() http.Handler {
	mux := http.NewServeMux()
	registerUser(mux)
	registerProduct(mux)
	registerOrder(mux)
	registerInvoice(mux)
	registerTicket(mux)
	return mux
}
