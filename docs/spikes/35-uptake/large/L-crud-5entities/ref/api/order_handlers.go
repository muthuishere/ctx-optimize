package api

import (
	"encoding/json"
	"net/http"
)

// orderHandlers serves /orders backed by an in-memory store.
type orderHandlers struct {
	store *store[Order]
}

func registerOrder(mux *http.ServeMux) {
	h := &orderHandlers{store: newStore[Order]()}
	mux.HandleFunc("POST /orders", h.create)
	mux.HandleFunc("GET /orders", h.list)
	mux.HandleFunc("GET /orders/{id}", h.get)
	mux.HandleFunc("PUT /orders/{id}", h.put)
	mux.HandleFunc("DELETE /orders/{id}", h.remove)
}

func parseOrder(w http.ResponseWriter, req *http.Request) (Order, bool) {
	var m map[string]any
	if err := json.NewDecoder(req.Body).Decode(&m); err != nil || m == nil {
		writeErrors(w, http.StatusBadRequest, []FieldError{{Field: "", Msg: "body must be a JSON object"}})
		return Order{}, false
	}
	v, errs := decodeOrder(m)
	if len(errs) == 0 {
		errs = v.Validate()
	}
	if len(errs) > 0 {
		writeErrors(w, http.StatusBadRequest, errs)
		return Order{}, false
	}
	return v, true
}

func (h *orderHandlers) create(w http.ResponseWriter, req *http.Request) {
	v, ok := parseOrder(w, req)
	if !ok {
		return
	}
	out := h.store.add(func(id string) Order {
		v.ID = id
		return v
	})
	writeJSON(w, http.StatusCreated, out)
}

func (h *orderHandlers) list(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, h.store.all())
}

func (h *orderHandlers) get(w http.ResponseWriter, req *http.Request) {
	v, ok := h.store.get(req.PathValue("id"))
	if !ok {
		writeNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *orderHandlers) put(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if _, ok := h.store.get(id); !ok {
		writeNotFound(w)
		return
	}
	v, ok := parseOrder(w, req)
	if !ok {
		return
	}
	v.ID = id
	h.store.put(id, v)
	writeJSON(w, http.StatusOK, v)
}

func (h *orderHandlers) remove(w http.ResponseWriter, req *http.Request) {
	if !h.store.del(req.PathValue("id")) {
		writeNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
