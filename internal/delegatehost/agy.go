package delegatehost

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// AgyAdapter manages AGY (Google Antigravity CLI) delegation, EXPERIMENTAL (ADR
// 2026-12-07-agy-host): managed ctx-*.md agent files in ~/.gemini/config/agents
// with a model TIER. Verified on agy 1.6.2: the tiers the loader accepts are
// inherit, flash_lite, flash and pro (any other value makes it skip the agent),
// and a file's tier wins over the Model argument of invoke_subagent. There is no
// routing hook: AGY lists file agents to the lead itself. AGY has no per-agent
// permission rules, so a role's tool list is the only limit and one that holds
// run_command can still write.
type AgyAdapter struct {
	ConfigDir string // default: ~/.gemini
	StateDir  string // default: $CTX_OPTIMIZE_STATE_DIR or ~/ctxoptimize
}

func NewAgyAdapter() (*AgyAdapter, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	stateDir := os.Getenv("CTX_OPTIMIZE_STATE_DIR")
	if stateDir == "" {
		stateDir = filepath.Join(home, "ctxoptimize")
	}
	return &AgyAdapter{ConfigDir: filepath.Join(home, ".gemini"), StateDir: stateDir}, nil
}

func (a *AgyAdapter) Name() string { return "agy" }

func (a *AgyAdapter) Capabilities() HostCaps {
	return HostCaps{SubagentFiles: true, FamilyModels: true}
}

func (a *AgyAdapter) agentsDir() string { return filepath.Join(a.ConfigDir, "config", "agents") }
func (a *AgyAdapter) ledgerPath() string {
	return filepath.Join(a.StateDir, "delegate-host-agy.json")
}

func (a *AgyAdapter) Detect() (HostInfo, error) {
	_, err := os.Stat(a.ConfigDir)
	_, lerr := exec.LookPath("agy")
	return HostInfo{Name: "agy", Installed: err == nil || lerr == nil, ConfigPath: a.ConfigDir, AgentsDir: a.agentsDir()}, nil
}

// agyRoles is the tier and tool list per role, each tier with its reason.
var agyRoles = map[string]struct {
	model, why string
	tools      []string
}{
	"ctx-scout": {"flash_lite", "search and compression: high volume, the lead checks the brief",
		[]string{"read_file", "run_command", "manage_task"}},
	"ctx-builder": {"flash", "bounded, specified edits that tests check",
		[]string{"read_file", "edit_file", "write_file", "run_command", "manage_task"}},
	"ctx-researcher": {"flash", "reading and summarising web sources",
		[]string{"read_file", "search_web"}},
	"ctx-verifier": {"inherit", "an adversarial check must not be weaker than the model that wrote the work",
		[]string{"read_file", "run_command", "manage_task"}},
}

// DefaultConfig reuses the four role prompts (the roles are the product, not the host).
func (a *AgyAdapter) DefaultConfig() HostConfig {
	base := (&ClaudeAdapter{}).DefaultConfig()
	roles := map[string]RoleConfig{}
	for name, rc := range base.Roles {
		r := agyRoles[name]
		rc.Model, rc.Effort, rc.Tools = r.model, "", r.tools
		roles[name] = rc
	}
	return HostConfig{Enabled: true, InstallAgents: true, Roles: roles}
}

func (a *AgyAdapter) DiscoverModels() ([]ModelOption, error) {
	var out []ModelOption
	for _, t := range []struct{ id, hint, tier string }{
		{"flash_lite", "lightest, for high-volume simple work", "budget"},
		{"flash", "lighter than pro, for simple tasks", "balanced"},
		{"pro", "larger model, for complex work", "frontier"},
		{"inherit", "the lead's model", ""},
	} {
		out = append(out, ModelOption{ID: t.id, Kind: "alias", Source: "alias", CostHint: t.hint, Tier: t.tier})
	}
	return out, nil
}

func agyTier(m string) bool {
	switch m {
	case "inherit", "flash_lite", "flash", "pro":
		return true
	}
	return false
}

func (a *AgyAdapter) modelFor(cfg HostConfig, rc RoleConfig) string {
	m := rc.Model
	if (cfg.ForceModel || m == "") && cfg.SubagentModel != "" {
		m = cfg.SubagentModel
	}
	if m == "" {
		m = "inherit"
	}
	return m
}

func renderAgyAgent(name string, rc RoleConfig, model string) []byte {
	var sb strings.Builder
	sb.WriteString("---\nname: " + name + "\n")
	sb.WriteString("description: " + quoteYAML(rc.Description) + "\n")
	sb.WriteString("model: " + model + "\n")
	sb.WriteString("subagent: true\nmainAgent: false\n")
	sb.WriteString("tools: [" + strings.Join(rc.Tools, ", ") + "]\n")
	sb.WriteString("---\n" + ManagedMarker + "\n\n" + strings.TrimSpace(rc.Prompt) + "\n")
	return []byte(sb.String())
}

func (a *AgyAdapter) Apply(cfg HostConfig, dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "agy", DryRun: dryRun}
	names := make([]string, 0, len(cfg.Roles))
	for n := range cfg.Roles {
		names = append(names, n)
	}
	sort.Strings(names)

	writes := map[string][]byte{}
	var deletes, next []string
	if cfg.InstallAgents {
		for _, name := range names {
			rc := cfg.Roles[name]
			path := filepath.Join(a.agentsDir(), name+".md")
			if !rc.Enabled {
				if isManagedFile(path) {
					deletes = append(deletes, path)
					rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "delete", Summary: "remove disabled managed agent " + name})
				}
				continue
			}
			model := a.modelFor(cfg, rc)
			if !agyTier(model) {
				return rep, fmt.Errorf("agy agent %s: model %q is not a tier agy accepts (inherit, flash_lite, flash, pro)", name, model)
			}
			want := renderAgyAgent(name, rc, model)
			existing, err := os.ReadFile(path)
			switch {
			case err == nil:
				if !strings.Contains(string(existing), ManagedMarker) && !cfg.ForceOverwrite {
					return rep, fmt.Errorf("refusing to overwrite user-authored agent %s (missing %s marker)", path, ManagedMarker)
				}
				if !bytes.Equal(existing, want) {
					writes[path] = want
					rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "update", Summary: fmt.Sprintf("update agent %s (model=%s)", name, model)})
				}
			case os.IsNotExist(err):
				writes[path] = want
				rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "create", Summary: fmt.Sprintf("create agent %s (model=%s)", name, model)})
			default:
				return rep, err
			}
			next = append(next, name)
		}
	}
	rep.Changed = len(rep.Actions) > 0
	if rep.Changed {
		rep.RestartRequired = true
		rep.RestartReason = "new agy sessions list the agents; running ones keep the old list."
	}
	if dryRun {
		return rep, nil
	}
	for p, content := range writes {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return rep, err
		}
		if err := writeFileAtomic(p, content, 0o644); err != nil {
			return rep, err
		}
	}
	for _, p := range deletes {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return rep, err
		}
	}
	ledger, _, err := loadLedger(a.ledgerPath())
	if err != nil {
		return rep, err
	}
	ledger.Host, ledger.ManagedAgents = "agy", next
	return rep, saveLedger(a.ledgerPath(), ledger)
}

func (a *AgyAdapter) Remove(dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "agy", DryRun: dryRun}
	ledger, has, err := loadLedger(a.ledgerPath())
	if err != nil {
		return rep, err
	}
	for _, name := range ledger.ManagedAgents {
		p := filepath.Join(a.agentsDir(), name+".md")
		if !isManagedFile(p) {
			continue
		}
		rep.Changed = true
		rep.Actions = append(rep.Actions, ChangeAction{Target: p, Op: "delete", Summary: "remove managed agent " + name})
		if !dryRun {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return rep, err
			}
		}
	}
	if has && !dryRun {
		if err := os.Remove(a.ledgerPath()); err != nil && !os.IsNotExist(err) {
			return rep, err
		}
	}
	return rep, nil
}

func (a *AgyAdapter) Status() (HostStatus, error) {
	info, _ := a.Detect()
	st := HostStatus{Host: "agy", Installed: info.Installed, ManagedAgents: []string{}, UserAgents: []string{}, Extra: map[string]string{}}
	ents, err := os.ReadDir(a.agentsDir())
	if err != nil && !os.IsNotExist(err) {
		return st, err
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".md")
		if isManagedFile(filepath.Join(a.agentsDir(), e.Name())) {
			st.ManagedAgents = append(st.ManagedAgents, name)
		} else {
			st.UserAgents = append(st.UserAgents, name)
		}
	}
	return st, nil
}

// Audit reports nothing: no AGY log reader is built.
func (a *AgyAdapter) Audit(days int) (AuditReport, error) {
	return AuditReport{Host: "agy", Days: days, MainModels: map[string]*ModelUsage{}, SubagentModels: map[string]*ModelUsage{},
		AgentCallsByModel: map[string]int{}, AgentCallsByType: map[string]int{}}, nil
}
