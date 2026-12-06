package dashboard

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/delegatehost"
)

// ProviderTemplate gives the dashboard UI (and API callers) ready-made env var
// shapes for providers whose model IDs cannot be known ahead of time (AWS
// Bedrock inference profiles/ARNs, Google Vertex AI, custom proxies).
type ProviderTemplate struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	EnvKeys     map[string]string `json:"env_keys"`
	SampleIDs   []string          `json:"sample_ids,omitempty"`
}

func defaultProviderTemplates() []ProviderTemplate {
	return []ProviderTemplate{
		{
			ID:          "anthropic",
			Label:       "Anthropic Direct (Aliases)",
			Description: "Use stable aliases (opus, sonnet, haiku) that auto-upgrade across releases.",
			EnvKeys:     map[string]string{},
			SampleIDs:   []string{"opus", "sonnet", "haiku", "fable", "inherit"},
		},
		{
			ID:          "aws-bedrock",
			Label:       "AWS Bedrock",
			Description: "Map opus/sonnet/haiku aliases to Bedrock inference profile IDs or ARNs (credentials stay in AWS env/profile, never stored here).",
			EnvKeys: map[string]string{
				"CLAUDE_CODE_USE_BEDROCK":        "1",
				"ANTHROPIC_DEFAULT_OPUS_MODEL":   "us.anthropic.claude-opus-4-6-v1:0",
				"ANTHROPIC_DEFAULT_SONNET_MODEL": "us.anthropic.claude-sonnet-4-6-v1:0",
				"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "us.anthropic.claude-haiku-4-5-v1:0",
			},
			SampleIDs: []string{
				"us.anthropic.claude-opus-4-6-v1:0",
				"us.anthropic.claude-sonnet-4-6-v1:0",
				"us.anthropic.claude-haiku-4-5-v1:0",
			},
		},
		{
			ID:          "google-vertex",
			Label:       "Google Cloud Vertex AI",
			Description: "Map family aliases to Vertex AI model IDs (auth stays in ADC/gcloud).",
			EnvKeys: map[string]string{
				"CLAUDE_CODE_USE_VERTEX":         "1",
				"ANTHROPIC_DEFAULT_OPUS_MODEL":   "claude-opus-4-6",
				"ANTHROPIC_DEFAULT_SONNET_MODEL": "claude-sonnet-4-6",
				"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "claude-haiku-4-5",
			},
		},
		{
			ID:          "custom",
			Label:       "Custom / Future Models",
			Description: "Enter any model ID or custom provider env var (e.g. Claude 6, enterprise gateway, or Devin GPT tiers).",
			EnvKeys:     map[string]string{},
		},
	}
}

type delegateHostView struct {
	Host         string                  `json:"host"`
	Info         delegatehost.HostInfo   `json:"info"`
	Capabilities delegatehost.HostCaps   `json:"capabilities"`
	Status       delegatehost.HostStatus `json:"status"`
	Config       delegatehost.HostConfig `json:"config"`
	HasSaved     bool                    `json:"has_saved"`
}

func (s *server) delegateRegistry() (*delegatehost.Registry, error) {
	if s.ops != nil && s.ops.DelegateRegistry != nil {
		return s.ops.DelegateRegistry()
	}
	return delegatehost.DefaultRegistry()
}

func (s *server) handleDelegateHosts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleDelegateHostsGet(w, r)
	case http.MethodPut:
		s.mutation(http.MethodPut, s.handleDelegateHostsPut)(w, r)
	case http.MethodDelete:
		s.mutation(http.MethodDelete, s.handleDelegateHostsDelete)(w, r)
	default:
		jsonError(w, http.StatusMethodNotAllowed, "method "+r.Method+" not allowed")
	}
}

func (s *server) handleDelegateHostsGet(w http.ResponseWriter, _ *http.Request) {
	reg, err := s.delegateRegistry()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]delegateHostView, 0, len(reg.Names()))
	for _, name := range reg.Names() {
		a, _ := reg.Get(name)
		info, _ := a.Detect()
		st, _ := a.Status()
		cfg := a.DefaultConfig()
		saved, hasSaved, err := delegatehost.LoadSavedHostConfig(s.root, name)
		if err == nil && hasSaved {
			cfg = saved
		}
		views = append(views, delegateHostView{
			Host:         name,
			Info:         info,
			Capabilities: a.Capabilities(),
			Status:       st,
			Config:       cfg,
			HasSaved:     hasSaved,
		})
	}
	jsonOK(w, map[string]any{
		"hosts":              views,
		"provider_templates": defaultProviderTemplates(),
	})
}

func (s *server) handleDelegateHostsPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Host   string                  `json:"host"`
		DryRun bool                    `json:"dry_run"`
		Config delegatehost.HostConfig `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	reg, err := s.delegateRegistry()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a, err := reg.Get(body.Host)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	rep, err := a.Apply(body.Config, body.DryRun)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.DryRun {
		_ = delegatehost.SaveHostConfig(s.root, body.Host, body.Config)
		_ = audit.Append(s.root, audit.Line{
			Actor:  "dashboard",
			Action: "delegate-host.apply",
			Target: body.Host,
		})
	}
	jsonOK(w, rep)
}

func (s *server) handleDelegateHostsDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Host   string `json:"host"`
		DryRun bool   `json:"dry_run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	reg, err := s.delegateRegistry()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a, err := reg.Get(body.Host)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	rep, err := a.Remove(body.DryRun)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.DryRun {
		_ = audit.Append(s.root, audit.Line{
			Actor:  "dashboard",
			Action: "delegate-host.remove",
			Target: body.Host,
		})
	}
	jsonOK(w, rep)
}

func (s *server) handleDelegateHostAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	host := r.URL.Query().Get("host")
	if host == "" {
		host = "claude"
	}
	days := 14
	if ds := r.URL.Query().Get("days"); ds != "" {
		if n, err := strconv.Atoi(ds); err == nil && n > 0 {
			days = n
		}
	}
	reg, err := s.delegateRegistry()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a, err := reg.Get(host)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	rep, err := a.Audit(days)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonOK(w, rep)
}
