package dashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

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

func (s *server) readInputCompressState() inputCompressState {
	sw := switches.Load(s.root, "")
	st := inputCompressState{
		TextOn:           sw.Effective(switches.InputCompression).On,
		ImageOn:          sw.Effective(switches.ImageCompression).On,
		AuditOn:          sw.Effective(switches.CompressAudit).On,
		Lines:            60,
		Bytes:            8192,
		SmartTestRun:     true,
		SmartDiagnostics: true,
		ImageMode:        "shrink",
		ImageMaxEdge:     1092,
		ImageOCREngine:   "auto",
		ImageGray:        false,
	}
	p := filepath.Join(s.root, "config.json")
	data, err := os.ReadFile(p)
	if err != nil {
		return st
	}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return st
	}
	if comp, ok := raw["compress"].(map[string]any); ok {
		if v, ok := comp["lines"].(float64); ok && v > 0 {
			st.Lines = int(v)
		}
		if v, ok := comp["bytes"].(float64); ok && v > 0 {
			st.Bytes = int(v)
		}
		if v, ok := comp["smart_test_run"].(bool); ok {
			st.SmartTestRun = v
		}
		if v, ok := comp["smart_diagnostics"].(bool); ok {
			st.SmartDiagnostics = v
		}
		if v, ok := comp["image_mode"].(string); ok && v != "" {
			st.ImageMode = v
		}
		if v, ok := comp["image_max_edge"].(float64); ok && v > 0 {
			st.ImageMaxEdge = int(v)
		}
		if v, ok := comp["image_ocr_engine"].(string); ok && v != "" {
			st.ImageOCREngine = v
		}
		if v, ok := comp["image_gray"].(bool); ok {
			st.ImageGray = v
		}
	}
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
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	raw[switches.InputCompression] = onOff(body.TextOn)
	raw[switches.ImageCompression] = onOff(body.ImageOn)
	raw[switches.CompressAudit] = onOff(body.AuditOn)

	comp, _ := raw["compress"].(map[string]any)
	if comp == nil {
		comp = map[string]any{}
	}
	if body.Lines > 0 {
		comp["lines"] = body.Lines
	}
	if body.Bytes > 0 {
		comp["bytes"] = body.Bytes
	}
	comp["smart_test_run"] = body.SmartTestRun
	comp["smart_diagnostics"] = body.SmartDiagnostics
	if body.ImageMode != "" {
		comp["image_mode"] = body.ImageMode
	}
	if body.ImageMaxEdge > 0 {
		comp["image_max_edge"] = body.ImageMaxEdge
	}
	if body.ImageOCREngine != "" {
		comp["image_ocr_engine"] = body.ImageOCREngine
	}
	comp["image_gray"] = body.ImageGray
	raw["compress"] = comp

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
