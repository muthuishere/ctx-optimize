package api

import (
	"encoding/json"
	"net/http"
)

// productHandlers serves /products backed by an in-memory store.
type productHandlers struct {
	store *store[Product]
}

func registerProduct(mux *http.ServeMux) {
	h := &productHandlers{store: newStore[Product]()}
	mux.HandleFunc("POST /products", h.create)
	mux.HandleFunc("GET /products", h.list)
	mux.HandleFunc("GET /products/{id}", h.get)
	mux.HandleFunc("PUT /products/{id}", h.put)
	mux.HandleFunc("DELETE /products/{id}", h.remove)
}

func parseProduct(w http.ResponseWriter, req *http.Request) (Product, bool) {
	var m map[string]any
	if err := json.NewDecoder(req.Body).Decode(&m); err != nil || m == nil {
		writeErrors(w, http.StatusBadRequest, []FieldError{{Field: "", Msg: "body must be a JSON object"}})
		return Product{}, false
	}
	v, errs := decodeProduct(m)
	if len(errs) == 0 {
		errs = v.Validate()
	}
	if len(errs) > 0 {
		writeErrors(w, http.StatusBadRequest, errs)
		return Product{}, false
	}
	return v, true
}

func (h *productHandlers) create(w http.ResponseWriter, req *http.Request) {
	v, ok := parseProduct(w, req)
	if !ok {
		return
	}
	out := h.store.add(func(id string) Product {
		v.ID = id
		return v
	})
	writeJSON(w, http.StatusCreated, out)
}

func (h *productHandlers) list(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, h.store.all())
}

func (h *productHandlers) get(w http.ResponseWriter, req *http.Request) {
	v, ok := h.store.get(req.PathValue("id"))
	if !ok {
		writeNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *productHandlers) put(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if _, ok := h.store.get(id); !ok {
		writeNotFound(w)
		return
	}
	v, ok := parseProduct(w, req)
	if !ok {
		return
	}
	v.ID = id
	h.store.put(id, v)
	writeJSON(w, http.StatusOK, v)
}

func (h *productHandlers) remove(w http.ResponseWriter, req *http.Request) {
	if !h.store.del(req.PathValue("id")) {
		writeNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
