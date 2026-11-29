package api

import (
	"encoding/json"
	"net/http"
)

// ticketHandlers serves /tickets backed by an in-memory store.
type ticketHandlers struct {
	store *store[Ticket]
}

func registerTicket(mux *http.ServeMux) {
	h := &ticketHandlers{store: newStore[Ticket]()}
	mux.HandleFunc("POST /tickets", h.create)
	mux.HandleFunc("GET /tickets", h.list)
	mux.HandleFunc("GET /tickets/{id}", h.get)
	mux.HandleFunc("PUT /tickets/{id}", h.put)
	mux.HandleFunc("DELETE /tickets/{id}", h.remove)
}

func parseTicket(w http.ResponseWriter, req *http.Request) (Ticket, bool) {
	var m map[string]any
	if err := json.NewDecoder(req.Body).Decode(&m); err != nil || m == nil {
		writeErrors(w, http.StatusBadRequest, []FieldError{{Field: "", Msg: "body must be a JSON object"}})
		return Ticket{}, false
	}
	v, errs := decodeTicket(m)
	if len(errs) == 0 {
		errs = v.Validate()
	}
	if len(errs) > 0 {
		writeErrors(w, http.StatusBadRequest, errs)
		return Ticket{}, false
	}
	return v, true
}

func (h *ticketHandlers) create(w http.ResponseWriter, req *http.Request) {
	v, ok := parseTicket(w, req)
	if !ok {
		return
	}
	out := h.store.add(func(id string) Ticket {
		v.ID = id
		return v
	})
	writeJSON(w, http.StatusCreated, out)
}

func (h *ticketHandlers) list(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, h.store.all())
}

func (h *ticketHandlers) get(w http.ResponseWriter, req *http.Request) {
	v, ok := h.store.get(req.PathValue("id"))
	if !ok {
		writeNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *ticketHandlers) put(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if _, ok := h.store.get(id); !ok {
		writeNotFound(w)
		return
	}
	v, ok := parseTicket(w, req)
	if !ok {
		return
	}
	v.ID = id
	h.store.put(id, v)
	writeJSON(w, http.StatusOK, v)
}

func (h *ticketHandlers) remove(w http.ResponseWriter, req *http.Request) {
	if !h.store.del(req.PathValue("id")) {
		writeNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
