package dashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// grayStash holds the grayscale menu while the toggle is off, so switching it back on restores it.
const grayStash = "image_gray_off"

type inputCompressState struct {
	TextOn           bool   `json:"text_on"`
	ImageOn          bool   `json:"image_on"`
	AuditOn          bool   `json:"audit_on"`
	Lines            int    `json:"lines"`
	Bytes            int    `json:"bytes"`
	SmartTestRun     bool   `json:"smart_test_run"`
	SmartDiagnostics bool   `json:"smart_diagnostics"`
	ImageMode        string `json:"image_mode"`
	ImageMaxEdge     int    `json:"image_max_edge"`
	ImageOCREngine   string `json:"image_ocr_engine"`
	ImageGray        bool   `json:"image_gray"`
}

// readInputCompressState is the form's view of the global config: the real
// values the CLI and the hooks use, with the CLI's own defaults where a key is
// unset (lines 25, bytes 8192, image_max_edge 1024). The PUT compares the
// submitted form with this, so an unchanged form changes nothing on disk.
func (s *server) readInputCompressState() inputCompressState {
	sw := switches.Load(s.root, "")
	st := inputCompressState{
		TextOn:           sw.Effective(switches.InputCompression).On,
		ImageOn:          sw.Effective(switches.ImageCompression).On,
		AuditOn:          sw.Effective(switches.CompressAudit).On,
		Lines:            25,
		Bytes:            8192,
		SmartTestRun:     true,
		SmartDiagnostics: true,
		ImageMode:        "shrink",
		ImageMaxEdge:     1024,
		ImageOCREngine:   "auto",
	}
	g, err := store.LoadGlobalConfig(s.root)
	if err != nil || g.Compress == nil {
		return st
	}
	c := g.Compress
	if c.Lines > 0 {
		st.Lines = c.Lines
	}
	if c.Bytes > 0 {
		st.Bytes = c.Bytes
	}
	if c.Smart != nil {
		if c.Smart.TestRun != nil {
			st.SmartTestRun = *c.Smart.TestRun
		}
		if c.Smart.Diagnostics != nil {
			st.SmartDiagnostics = *c.Smart.Diagnostics
		}
	}
	if c.ImageMode != "" {
		st.ImageMode = c.ImageMode
	}
	if c.ImageMaxEdge > 0 {
		st.ImageMaxEdge = c.ImageMaxEdge
	}
	if c.ImageOCREngine != "" {
		st.ImageOCREngine = c.ImageOCREngine
	}
	st.ImageGray = c.ImageGray != ""
	return st
}

func (s *server) handleInputCompress(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, s.readInputCompressState())
	case http.MethodPut:
		s.mutation(http.MethodPut, s.handleInputCompressPut)(w, r)
	default:
		jsonError(w, http.StatusMethodNotAllowed, "method "+r.Method+" not allowed")
	}
}

func (s *server) handleInputCompressPut(w http.ResponseWriter, r *http.Request) {
	var body inputCompressState
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	p := filepath.Join(s.root, "config.json")
	raw := map[string]any{}
	if data, err := os.ReadFile(p); err == nil {
		if err := json.Unmarshal(data, &raw); err != nil {
			jsonError(w, http.StatusBadRequest, "malformed config.json: "+err.Error())
			return
		}
	}
	// Only what the user changed is written, in exactly the shape the CLI reads
	// (compress.smart.*, image_gray as a percentage string). Saving an unchanged
	// form therefore leaves the file untouched, byte for byte.
	cur := s.readInputCompressState()
	changed := false
	comp, _ := raw["compress"].(map[string]any)
	hadComp := comp != nil
	if comp == nil {
		comp = map[string]any{}
	}
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	sw := func(key string, want, have bool) {
		if want != have {
			raw[key] = onOff(want)
			changed = true
		}
	}
	sw(switches.InputCompression, body.TextOn, cur.TextOn)
	sw(switches.ImageCompression, body.ImageOn, cur.ImageOn)
	sw(switches.CompressAudit, body.AuditOn, cur.AuditOn)
	num := func(key string, want, have int) {
		if want > 0 && want != have {
			comp[key] = want
			changed = true
		}
	}
	num("lines", body.Lines, cur.Lines)
	num("bytes", body.Bytes, cur.Bytes)
	num("image_max_edge", body.ImageMaxEdge, cur.ImageMaxEdge)
	str := func(key, want, have string) {
		if want != "" && want != have {
			comp[key] = want
			changed = true
		}
	}
	str("image_mode", body.ImageMode, cur.ImageMode)
	str("image_ocr_engine", body.ImageOCREngine, cur.ImageOCREngine)
	smart := func(key string, want, have bool) {
		if want == have {
			return
		}
		sm, _ := comp["smart"].(map[string]any)
		if sm == nil {
			sm = map[string]any{}
		}
		sm[key] = want
		comp["smart"] = sm
		changed = true
	}
	smart("test_run", body.SmartTestRun, cur.SmartTestRun)
	smart("diagnostics", body.SmartDiagnostics, cur.SmartDiagnostics)
	if body.ImageGray != cur.ImageGray {
		if body.ImageGray {
			// Back on: restore what was there before it was switched off (a custom "30"
			// must not come back as the default menu), else the default grayscale menu.
			if v, _ := comp[grayStash].(string); v != "" {
				comp["image_gray"] = v
			} else {
				comp["image_gray"] = store.DefaultImageGray
			}
			delete(comp, grayStash)
		} else {
			if v, _ := comp["image_gray"].(string); v != "" {
				comp[grayStash] = v
			}
			delete(comp, "image_gray")
		}
		changed = true
	}
	// Repair what an older dashboard wrote. Evidence of it: a non-string image_gray or flat
	// smart_* keys. Then: a boolean image_gray becomes the real string, a flat smart_*=false
	// moves to compress.smart.* (true was the default: dropped), and the two values that
	// dashboard invented (lines 60, image_max_edge 1092 — the CLI's defaults are 25 and 1024)
	// stop being live settings the user never chose.
	corrupted := false
	if g, ok := comp["image_gray"]; ok {
		if _, isStr := g.(string); !isStr {
			corrupted = true
		}
	}
	for _, k := range []string{"smart_test_run", "smart_diagnostics"} {
		if _, ok := comp[k]; ok {
			corrupted = true
		}
	}
	if corrupted {
		if g, ok := comp["image_gray"]; ok {
			if _, isStr := g.(string); !isStr {
				if on, _ := g.(bool); on {
					comp["image_gray"] = store.DefaultImageGray
				} else {
					delete(comp, "image_gray")
				}
			}
		}
		for flat, real := range map[string]string{"smart_test_run": "test_run", "smart_diagnostics": "diagnostics"} {
			if v, ok := comp[flat]; ok {
				if off, isBool := v.(bool); isBool && !off {
					sm, _ := comp["smart"].(map[string]any)
					if sm == nil {
						sm = map[string]any{}
					}
					if _, set := sm[real]; !set {
						sm[real] = false
					}
					comp["smart"] = sm
				}
				delete(comp, flat)
			}
		}
		if v, ok := comp["lines"].(float64); ok && v == 60 && body.Lines == cur.Lines { // untouched in this save
			delete(comp, "lines")
		}
		if v, ok := comp["image_max_edge"].(float64); ok && v == 1092 && body.ImageMaxEdge == cur.ImageMaxEdge {
			delete(comp, "image_max_edge")
		}
		changed = true
	}
	if !changed {
		jsonOK(w, cur)
		return
	}
	if len(comp) > 0 || hadComp {
		raw["compress"] = comp
	}

	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp := p + ".tmp.ctxopt"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = audit.Append(s.root, audit.Line{
		Actor:  "dashboard",
		Action: "input-compress.update",
		Target: "global",
	})
	jsonOK(w, s.readInputCompressState())
}
