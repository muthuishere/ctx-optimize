package inv

import (
	"encoding/json"
	"net/http"
	"strconv"
)

type handlers struct{ st *store }

func decode(r *http.Request, v any) bool {
	return json.NewDecoder(r.Body).Decode(v) == nil
}

func (h *handlers) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handlers) readInput(w http.ResponseWriter, r *http.Request) (itemInput, bool) {
	var in itemInput
	if !decode(r, &in) {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return in, false
	}
	if fe := validate(in); fe != nil {
		writeErr(w, http.StatusUnprocessableEntity, fe.Msg, fe.Field)
		return in, false
	}
	return in, true
}

func (h *handlers) create(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readInput(w, r)
	if !ok {
		return
	}
	it, err := h.st.create(in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, it)
}

func (h *handlers) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	minQty, limit := 0, 0
	if v := q.Get("min_qty"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "min_qty must be an integer >= 0", "")
			return
		}
		minQty = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "limit must be an integer >= 1", "")
			return
		}
		limit = n
	}
	writeJSON(w, http.StatusOK, listResponse{Items: h.st.list(minQty, limit)})
}

func (h *handlers) get(w http.ResponseWriter, r *http.Request) {
	it, err := h.st.get(r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (h *handlers) replace(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readInput(w, r)
	if !ok {
		return
	}
	it, err := h.st.replace(r.PathValue("id"), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (h *handlers) remove(w http.ResponseWriter, r *http.Request) {
	if err := h.st.remove(r.PathValue("id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) adjust(w http.ResponseWriter, r *http.Request) {
	var in adjustInput
	if !decode(r, &in) {
		writeErr(w, http.StatusBadRequest, "invalid JSON body", "")
		return
	}
	it, err := h.st.adjust(r.PathValue("id"), in.Delta)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}
