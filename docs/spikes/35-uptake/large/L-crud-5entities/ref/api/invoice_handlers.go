package api

import (
	"encoding/json"
	"net/http"
)

// invoiceHandlers serves /invoices backed by an in-memory store.
type invoiceHandlers struct {
	store *store[Invoice]
}

func registerInvoice(mux *http.ServeMux) {
	h := &invoiceHandlers{store: newStore[Invoice]()}
	mux.HandleFunc("POST /invoices", h.create)
	mux.HandleFunc("GET /invoices", h.list)
	mux.HandleFunc("GET /invoices/{id}", h.get)
	mux.HandleFunc("PUT /invoices/{id}", h.put)
	mux.HandleFunc("DELETE /invoices/{id}", h.remove)
}

func parseInvoice(w http.ResponseWriter, req *http.Request) (Invoice, bool) {
	var m map[string]any
	if err := json.NewDecoder(req.Body).Decode(&m); err != nil || m == nil {
		writeErrors(w, http.StatusBadRequest, []FieldError{{Field: "", Msg: "body must be a JSON object"}})
		return Invoice{}, false
	}
	v, errs := decodeInvoice(m)
	if len(errs) == 0 {
		errs = v.Validate()
	}
	if len(errs) > 0 {
		writeErrors(w, http.StatusBadRequest, errs)
		return Invoice{}, false
	}
	return v, true
}

func (h *invoiceHandlers) create(w http.ResponseWriter, req *http.Request) {
	v, ok := parseInvoice(w, req)
	if !ok {
		return
	}
	out := h.store.add(func(id string) Invoice {
		v.ID = id
		return v
	})
	writeJSON(w, http.StatusCreated, out)
}

func (h *invoiceHandlers) list(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, h.store.all())
}

func (h *invoiceHandlers) get(w http.ResponseWriter, req *http.Request) {
	v, ok := h.store.get(req.PathValue("id"))
	if !ok {
		writeNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *invoiceHandlers) put(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if _, ok := h.store.get(id); !ok {
		writeNotFound(w)
		return
	}
	v, ok := parseInvoice(w, req)
	if !ok {
		return
	}
	v.ID = id
	h.store.put(id, v)
	writeJSON(w, http.StatusOK, v)
}

func (h *invoiceHandlers) remove(w http.ResponseWriter, req *http.Request) {
	if !h.store.del(req.PathValue("id")) {
		writeNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
