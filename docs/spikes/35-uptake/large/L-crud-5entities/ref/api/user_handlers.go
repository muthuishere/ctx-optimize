package api

import (
	"encoding/json"
	"net/http"
)

// userHandlers serves /users backed by an in-memory store.
type userHandlers struct {
	store *store[User]
}

func registerUser(mux *http.ServeMux) {
	h := &userHandlers{store: newStore[User]()}
	mux.HandleFunc("POST /users", h.create)
	mux.HandleFunc("GET /users", h.list)
	mux.HandleFunc("GET /users/{id}", h.get)
	mux.HandleFunc("PUT /users/{id}", h.put)
	mux.HandleFunc("DELETE /users/{id}", h.remove)
}

func parseUser(w http.ResponseWriter, req *http.Request) (User, bool) {
	var m map[string]any
	if err := json.NewDecoder(req.Body).Decode(&m); err != nil || m == nil {
		writeErrors(w, http.StatusBadRequest, []FieldError{{Field: "", Msg: "body must be a JSON object"}})
		return User{}, false
	}
	v, errs := decodeUser(m)
	if len(errs) == 0 {
		errs = v.Validate()
	}
	if len(errs) > 0 {
		writeErrors(w, http.StatusBadRequest, errs)
		return User{}, false
	}
	return v, true
}

func (h *userHandlers) create(w http.ResponseWriter, req *http.Request) {
	v, ok := parseUser(w, req)
	if !ok {
		return
	}
	out := h.store.add(func(id string) User {
		v.ID = id
		return v
	})
	writeJSON(w, http.StatusCreated, out)
}

func (h *userHandlers) list(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, h.store.all())
}

func (h *userHandlers) get(w http.ResponseWriter, req *http.Request) {
	v, ok := h.store.get(req.PathValue("id"))
	if !ok {
		writeNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *userHandlers) put(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if _, ok := h.store.get(id); !ok {
		writeNotFound(w)
		return
	}
	v, ok := parseUser(w, req)
	if !ok {
		return
	}
	v.ID = id
	h.store.put(id, v)
	writeJSON(w, http.StatusOK, v)
}

func (h *userHandlers) remove(w http.ResponseWriter, req *http.Request) {
	if !h.store.del(req.PathValue("id")) {
		writeNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
