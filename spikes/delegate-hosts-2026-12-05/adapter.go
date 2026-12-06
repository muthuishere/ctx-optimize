package delegatehost

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// ManagedMarker identifies files owned by ctx-optimize delegate-hosts so
// install/uninstall never clobbers or deletes user-authored files.
const ManagedMarker = "<!-- ctx-optimize:managed:delegate-host -->"

// HostCaps declares what a given agent CLI supports natively.
type HostCaps struct {
	SubagentFiles bool `json:"subagent_files"`
	SubagentEnv   bool `json:"subagent_env"`
	Hooks         bool `json:"hooks"`
	Skills        bool `json:"skills"`
	FamilyModels  bool `json:"family_models"`
	AuditLogs     bool `json:"audit_logs"`
}

// HostInfo summarizes detection of a host CLI on this machine.
type HostInfo struct {
	Name       string `json:"name"`
	Installed  bool   `json:"installed"`
	ConfigPath string `json:"config_path"`
	AgentsDir  string `json:"agents_dir,omitempty"`
}

// ModelOption is a dynamically discovered model choice (alias or exact ID).
type ModelOption struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // "alias" | "exact"
	ResolvesTo  string `json:"resolves_to,omitempty"`
	Source      string `json:"source"` // "alias" | "settings" | "logs" | "cli"
	Recommended bool   `json:"recommended,omitempty"`
}

// RoleConfig defines one delegated specialist role.
type RoleConfig struct {
	Enabled     bool     `json:"enabled"`
	Model       string   `json:"model"`
	Effort      string   `json:"effort"`
	ReadOnly    bool     `json:"read_only,omitempty"`
	Description string   `json:"description,omitempty"`
	Tools       []string `json:"tools,omitempty"`
	Prompt      string   `json:"prompt,omitempty"`
}

// HostConfig is the declarative, user-editable configuration for a host.
type HostConfig struct {
	Enabled             bool                  `json:"enabled"`
	SubagentModel       string                `json:"subagent_model"`
	SubagentEffort      string                `json:"subagent_effort"`
	ForceModel          bool                  `json:"force_model"`
	InstallAgents       bool                  `json:"install_agents"`
	InstallHook         bool                  `json:"install_hook"`
	WarnInvertedAdvisor bool                  `json:"warn_inverted_advisor"`
	ForceOverwrite      bool                  `json:"force_overwrite,omitempty"`
	Roles               map[string]RoleConfig `json:"roles"`
}

// ChangeAction describes one planned or applied mutation.
type ChangeAction struct {
	Target  string `json:"target"`
	Op      string `json:"op"` // "create" | "update" | "delete" | "noop"
	Summary string `json:"summary"`
}

// ChangeReport summarizes an Apply or Remove operation.
type ChangeReport struct {
	Host            string         `json:"host"`
	DryRun          bool           `json:"dry_run"`
	Changed         bool           `json:"changed"`
	RestartRequired bool           `json:"restart_required"`
	RestartReason   string         `json:"restart_reason,omitempty"`
	Actions         []ChangeAction `json:"actions"`
}

// HostStatus describes the live state of a host's delegation config.
type HostStatus struct {
	Host             string            `json:"host"`
	Installed        bool              `json:"installed"`
	MainModel        string            `json:"main_model,omitempty"`
	MainEffort       string            `json:"main_effort,omitempty"`
	AdvisorModel     string            `json:"advisor_model,omitempty"`
	SubagentModel    string            `json:"subagent_model,omitempty"`
	SubagentEffort   string            `json:"subagent_effort,omitempty"`
	ForceModel       bool              `json:"force_model"`
	HookInstalled    bool              `json:"hook_installed"`
	ManagedAgents    []string          `json:"managed_agents"`
	UserAgents       []string          `json:"user_agents"`
	Warnings         []string          `json:"warnings,omitempty"`
	DiscoveredModels []ModelOption     `json:"discovered_models,omitempty"`
	Extra            map[string]string `json:"extra,omitempty"`
}

// ModelUsage aggregates turns and tokens for one model.
type ModelUsage struct {
	Turns       int   `json:"turns"`
	InputTokens int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CacheWrite  int64 `json:"cache_write_tokens"`
	CacheRead   int64 `json:"cache_read_tokens"`
}

// AuditReport summarizes recent host session/subagent usage.
type AuditReport struct {
	Host                 string                 `json:"host"`
	Days                 int                    `json:"days"`
	MainFiles            int                    `json:"main_files"`
	SubagentFiles        int                    `json:"subagent_files"`
	MainModels           map[string]*ModelUsage `json:"main_models"`
	SubagentModels       map[string]*ModelUsage `json:"subagent_models"`
	AgentCallsTotal      int                    `json:"agent_calls_total"`
	AgentCallsByModel    map[string]int         `json:"agent_calls_by_model"`
	AgentCallsByType     map[string]int         `json:"agent_calls_by_type"`
}

// HostAdapter is the single interface each agent CLI implements.
// Adding a new CLI (devin, codex, opencode, cursor...) = one new adapter file.
type HostAdapter interface {
	Name() string
	Detect() (HostInfo, error)
	Capabilities() HostCaps
	DefaultConfig() HostConfig
	DiscoverModels() ([]ModelOption, error)
	Apply(cfg HostConfig, dryRun bool) (ChangeReport, error)
	Remove(dryRun bool) (ChangeReport, error)
	Status() (HostStatus, error)
	Audit(days int) (AuditReport, error)
}

// Registry holds all registered host adapters.
type Registry struct {
	adapters map[string]HostAdapter
}

func NewRegistry(adapters ...HostAdapter) *Registry {
	r := &Registry{adapters: make(map[string]HostAdapter, len(adapters))}
	for _, a := range adapters {
		r.adapters[a.Name()] = a
	}
	return r
}

func (r *Registry) Get(name string) (HostAdapter, error) {
	a, ok := r.adapters[name]
	if !ok {
		return nil, fmt.Errorf("unknown host %q (supported: %v)", name, r.Names())
	}
	return a, nil
}

func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.adapters))
	for k := range r.adapters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// EnvBackup records whether an env key existed prior to ctx-optimize managing it.
type EnvBackup struct {
	Existed bool   `json:"existed"`
	Value   string `json:"value,omitempty"`
}

// StateLedger tracks only keys ctx-optimize introduced/modified so Remove()
// restores prior user values cleanly.
type StateLedger struct {
	Host           string               `json:"host"`
	ManagedEnv     map[string]EnvBackup `json:"managed_env,omitempty"`
	ManagedAgents  []string             `json:"managed_agents,omitempty"`
	HookInstalled  bool                 `json:"hook_installed"`
}

func loadLedger(path string) (StateLedger, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return StateLedger{ManagedEnv: map[string]EnvBackup{}}, false, nil
	}
	if err != nil {
		return StateLedger{}, false, err
	}
	var l StateLedger
	if err := json.Unmarshal(data, &l); err != nil {
		return StateLedger{}, false, fmt.Errorf("parse state ledger %s: %w", path, err)
	}
	if l.ManagedEnv == nil {
		l.ManagedEnv = map[string]EnvBackup{}
	}
	return l, true, nil
}

func saveLedger(path string, l StateLedger) error {
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writeFileAtomic(path, b, 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil {
		perm = fi.Mode().Perm()
	}
	tmp := path + ".tmp.ctxopt"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
