package delegatehost

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// OpenCodeAdapter manages host-native subagent routing for OpenCode (ADR
// 2026-12-06-opencode-host, on the ADR 2026-12-05 pattern): managed
// ctx-*.md agent files in <config>/agents with mode: subagent and, when the user
// chooses one, a model written "provider/model" (OpenCode's own form).
//
// What differs from Claude, by design and verified on the v2 source: models are
// provider-qualified, so NOTHING is hard-coded and a role with no model
// inherits the lead's (OpenCode's rule: explicit model input > agent model >
// inherited); there is no effort field; there is no routing hook (the lead
// agent reads the roles from the subagent tool's own list); and sessions live in
// SQLite, which the main binary has no driver for, so audit reports nothing.
type OpenCodeAdapter struct {
	ConfigDir     string // default: $OPENCODE_CONFIG_DIR, $XDG_CONFIG_HOME/opencode, ~/.config/opencode
	StateDir      string // default: $CTX_OPTIMIZE_STATE_DIR or ~/ctxoptimize
	SkipCLIDiscov bool   // true in unit tests to avoid shelling out to `opencode models`
}

func NewOpenCodeAdapter() (*OpenCodeAdapter, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cfgDir := filepath.Join(home, ".config", "opencode")
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		cfgDir = filepath.Join(xdg, "opencode")
	}
	if d := os.Getenv("OPENCODE_CONFIG_DIR"); d != "" {
		cfgDir = d
	}
	stateDir := os.Getenv("CTX_OPTIMIZE_STATE_DIR")
	if stateDir == "" {
		stateDir = filepath.Join(home, "ctxoptimize")
	}
	return &OpenCodeAdapter{ConfigDir: cfgDir, StateDir: stateDir}, nil
}

func (o *OpenCodeAdapter) Name() string { return "opencode" }

func (o *OpenCodeAdapter) Capabilities() HostCaps {
	return HostCaps{SubagentFiles: true, SubagentEnv: false, Hooks: false, Skills: true, FamilyModels: false, AuditLogs: false}
}

func (o *OpenCodeAdapter) agentsDir() string    { return filepath.Join(o.ConfigDir, "agents") }
func (o *OpenCodeAdapter) settingsPath() string { return filepath.Join(o.ConfigDir, "opencode.json") }
func (o *OpenCodeAdapter) ledgerPath() string {
	return filepath.Join(o.StateDir, "delegate-host-opencode.json")
}

func (o *OpenCodeAdapter) binary() string {
	if p, err := exec.LookPath("opencode"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".opencode", "bin", "opencode")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func (o *OpenCodeAdapter) Detect() (HostInfo, error) {
	_, err := os.Stat(o.ConfigDir)
	return HostInfo{Name: "opencode", Installed: err == nil || o.binary() != "", ConfigPath: o.settingsPath(), AgentsDir: o.agentsDir()}, nil
}

// DefaultConfig reuses the four role prompts of the Claude adapter (the roles are
// the product, not the host) but leaves every model empty: OpenCode model IDs
// are provider-qualified and cannot be guessed.
func (o *OpenCodeAdapter) DefaultConfig() HostConfig {
	base := (&ClaudeAdapter{}).DefaultConfig()
	roles := map[string]RoleConfig{}
	for name, rc := range base.Roles {
		rc.Model, rc.Effort = "", "" // Tools stays: it records which roles need a shell (see renderOpenCodeAgent)
		roles[name] = rc
	}
	return HostConfig{
		Enabled:               true,
		InstallAgents:         true,
		PreferredFamilyModels: map[string]string{},
		Roles:                 roles,
	}
}

// DiscoverModels lists, without hard-coding any version: the models already named in
// opencode.json (model, small_model, per-agent), in agent files, the user's custom
// models, and `opencode models` when the CLI is present (5 s cap).
func (o *OpenCodeAdapter) DiscoverModels() ([]ModelOption, error) {
	seen := map[string]ModelOption{}
	add := func(id, src string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; !ok {
			seen[id] = ModelOption{ID: id, Kind: "exact", Source: src}
		}
	}
	if m, exists, err := readSettingsMap(o.settingsPath()); err == nil && exists {
		for _, k := range []string{"model", "small_model"} {
			if s, _ := m[k].(string); s != "" {
				add(s, "settings")
			}
		}
		if ag, ok := m["agent"].(map[string]any); ok {
			for _, v := range ag {
				if am, ok := v.(map[string]any); ok {
					if s, _ := am["model"].(string); s != "" {
						add(s, "settings")
					}
				}
			}
		}
	}
	if ents, err := os.ReadDir(o.agentsDir()); err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(o.agentsDir(), e.Name())); err == nil {
				add(frontmatterValue(string(b), "model"), "agents")
			}
		}
	}
	if saved, ok, err := LoadSavedHostConfig(o.StateDir, "opencode"); err == nil && ok {
		for _, cm := range saved.CustomModels {
			add(cm.ID, "custom")
		}
	}
	if bin := o.binary(); bin != "" && !o.SkipCLIDiscov {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, bin, "models").Output(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if f := strings.Fields(line); len(f) == 1 && strings.Contains(f[0], "/") {
					add(f[0], "cli")
				}
			}
		}
	}
	out := make([]ModelOption, 0, len(seen))
	for _, m := range seen {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// frontmatterValue reads one top-level scalar from a markdown file's YAML frontmatter.
func frontmatterValue(doc, key string) string {
	if !strings.HasPrefix(doc, "---\n") {
		return ""
	}
	end := strings.Index(doc[4:], "\n---")
	if end < 0 {
		return ""
	}
	for _, line := range strings.Split(doc[4:4+end], "\n") {
		if strings.HasPrefix(line, key+":") {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, key+":")), "\"'")
		}
	}
	return ""
}

// cheapModelTokens are the words providers put in their small models' ids, best first.
// Only matched as whole "-" separated words, so "gemini" never counts as "mini".
var cheapModelTokens = []string{"flash", "mini", "haiku", "lite", "nano", "small", "luna"}

// autoSubagentModel is the worker model when the user chose none. OpenCode's model list carries
// no prices, so: the user's own small_model; else the newest small-named model of the SAME provider
// as the configured main model (its credential is known to work). Otherwise none: the workers
// inherit the main model, which saves no money, and the note says so.
func (o *OpenCodeAdapter) autoSubagentModel() (model, note string) {
	m, _, err := readSettingsMap(o.settingsPath())
	if err != nil {
		m = nil
	}
	if s, _ := m["small_model"].(string); s != "" {
		return s, "worker model " + s + " (your small_model)"
	}
	const none = "no cheaper model found: the workers inherit your main model (pass --subagent-model <provider/model>)"
	main, _ := m["model"].(string)
	provider, _, ok := strings.Cut(main, "/")
	if !ok {
		return "", none
	}
	models, err := o.DiscoverModels()
	if err != nil {
		return "", none
	}
	for _, tok := range cheapModelTokens {
		best := ""
		for _, mo := range models { // sorted by id: the last match is the newest version
			p, name, _ := strings.Cut(mo.ID, "/")
			if p != provider {
				continue
			}
			words := "-" + name + "-"
			// "-fast" variants are priced above their base model
			if strings.Contains(words, "-"+tok+"-") && !strings.Contains(words, "-fast-") {
				best = mo.ID
			}
		}
		if best != "" {
			return best, "worker model " + best + " (picked by name from " + provider + "; change it with --subagent-model)"
		}
	}
	return "", none
}

// modelFor is the model written into a role: ForceModel overrides every role with the
// default; otherwise the role's own choice, then the default, then none (inherit).
func (o *OpenCodeAdapter) modelFor(cfg HostConfig, rc RoleConfig) string {
	if cfg.ForceModel && cfg.SubagentModel != "" {
		return cfg.SubagentModel
	}
	if rc.Model != "" {
		return rc.Model
	}
	return cfg.SubagentModel
}

// needsShell: a role whose prompt runs commands (ctx-optimize verbs, tests) lists the
// shell tool; the others (a web researcher) never need it.
func needsShell(rc RoleConfig) bool {
	for _, t := range rc.Tools {
		if strings.EqualFold(t, "bash") || strings.EqualFold(t, "shell") {
			return true
		}
	}
	return false
}

// openCodeReadVerbs are the ctx-optimize verbs that only read the store.
var openCodeReadVerbs = []string{"query", "card", "change-plan", "affected", "path", "hubs", "nodes", "edges", "deps", "search", "boundaries", "read-lines"}

// renderOpenCodeAgent writes one agent file. Read-only roles deny the edit tools (edit, write
// and patch share OpenCode's "edit" permission) and gate the shell, which can write whatever
// the edit tools cannot: "deny" for a role that never needs it, "ask" for one that does (the
// scout and verifier run commands), so a read-only role is never silently able to modify files.
// The permissions list is last-match-wins, as in the user's own advisor.md.
func renderOpenCodeAgent(rc RoleConfig, model string) []byte {
	var sb strings.Builder
	sb.WriteString("---\n")
	if rc.Description != "" {
		sb.WriteString("description: " + quoteYAML(rc.Description) + "\n")
	}
	sb.WriteString("mode: subagent\n")
	if model != "" {
		sb.WriteString("model: " + model + "\n")
	}
	if rc.ReadOnly {
		sb.WriteString("permissions:\n")
		for _, a := range []string{"edit", "write", "patch", "apply_patch"} {
			sb.WriteString("  - action: " + a + "\n    resource: \"*\"\n    effect: deny\n")
		}
		shell := "deny"
		if needsShell(rc) {
			shell = "ask"
		}
		sb.WriteString("  - action: shell\n    resource: \"*\"\n    effect: " + shell + "\n")
		if shell == "ask" {
			// An "ask" is rejected outright in a non-interactive run, which left the scout unable to run the one
			// tool its description starts with. Only the store's read verbs are allowed outright.
			for _, v := range openCodeReadVerbs {
				sb.WriteString("  - action: shell\n    resource: \"ctx-optimize " + v + " *\"\n    effect: allow\n")
			}
		}
	}
	sb.WriteString("---\n")
	sb.WriteString(ManagedMarker + "\n\n")
	sb.WriteString(strings.TrimSpace(rc.Prompt))
	sb.WriteString("\n")
	return []byte(sb.String())
}

func quoteYAML(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s) + "\""
}

func (o *OpenCodeAdapter) Apply(cfg HostConfig, dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "opencode", DryRun: dryRun}
	ledger, _, err := loadLedger(o.ledgerPath())
	if err != nil {
		return rep, err
	}
	ledger.Host = "opencode"

	roleNames := make([]string, 0, len(cfg.Roles))
	for name := range cfg.Roles {
		roleNames = append(roleNames, name)
	}
	sort.Strings(roleNames)

	plannedWrites := map[string][]byte{}
	var plannedDeletes, next []string
	auto := ""
	if cfg.InstallAgents && cfg.SubagentModel == "" {
		var note string
		auto, note = o.autoSubagentModel()
		rep.Actions = append(rep.Actions, ChangeAction{Target: o.agentsDir(), Op: "note", Summary: note})
	}
	if cfg.InstallAgents {
		for _, name := range roleNames {
			rc := cfg.Roles[name]
			path := filepath.Join(o.agentsDir(), name+".md")
			if !rc.Enabled {
				if isManagedFile(path) {
					plannedDeletes = append(plannedDeletes, path)
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "delete", Summary: "remove disabled managed agent " + name})
				}
				continue
			}
			model := o.modelFor(cfg, rc)
			if model == "" {
				model = auto
			}
			want := renderOpenCodeAgent(rc, model)
			shown := model
			if shown == "" {
				shown = "inherit"
			}
			existing, err := os.ReadFile(path)
			switch {
			case err == nil:
				if !strings.Contains(string(existing), ManagedMarker) && !cfg.ForceOverwrite {
					return rep, fmt.Errorf("refusing to overwrite user-authored agent %s (missing %s marker)", path, ManagedMarker)
				}
				if !bytes.Equal(existing, want) {
					plannedWrites[path] = want
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "update", Summary: fmt.Sprintf("update agent %s (model=%s)", name, shown)})
				}
			case os.IsNotExist(err):
				plannedWrites[path] = want
				rep.Changed = true
				rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "create", Summary: fmt.Sprintf("create agent %s (model=%s)", name, shown)})
			default:
				return rep, err
			}
			next = append(next, name)
		}
	}
	keep := map[string]bool{}
	for _, n := range next {
		keep[n] = true
	}
	for _, old := range ledger.ManagedAgents {
		if !keep[old] {
			p := filepath.Join(o.agentsDir(), old+".md")
			if isManagedFile(p) {
				plannedDeletes = append(plannedDeletes, p)
				rep.Changed = true
				rep.Actions = append(rep.Actions, ChangeAction{Target: p, Op: "delete", Summary: "remove stale managed agent " + old})
			}
		}
	}
	ledger.ManagedAgents = next
	if rep.Changed {
		rep.RestartRequired = true
		rep.RestartReason = "OpenCode reads agent files when a session starts; hot reload of <config>/agents is not verified, so restart running OpenCode sessions to pick this up."
	}
	if dryRun {
		return rep, nil
	}
	for p, content := range plannedWrites {
		if err := writeFileAtomic(p, content, 0o644); err != nil {
			return rep, err
		}
	}
	for _, p := range plannedDeletes {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return rep, err
		}
	}
	return rep, saveLedger(o.ledgerPath(), ledger)
}

func (o *OpenCodeAdapter) Remove(dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "opencode", DryRun: dryRun}
	ledger, has, err := loadLedger(o.ledgerPath())
	if err != nil {
		return rep, err
	}
	for _, name := range ledger.ManagedAgents {
		p := filepath.Join(o.agentsDir(), name+".md")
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
	if rep.Changed {
		rep.RestartRequired = true
		rep.RestartReason = "restart running OpenCode sessions so the removed agents leave their list."
	}
	if has && !dryRun {
		if err := os.Remove(o.ledgerPath()); err != nil && !os.IsNotExist(err) {
			return rep, err
		}
	}
	return rep, nil
}

func (o *OpenCodeAdapter) Status() (HostStatus, error) {
	info, _ := o.Detect()
	st := HostStatus{Host: "opencode", Installed: info.Installed, ManagedAgents: []string{}, UserAgents: []string{}, Extra: map[string]string{}}
	if m, exists, err := readSettingsMap(o.settingsPath()); err == nil && exists {
		st.MainModel, _ = m["model"].(string)
	}
	models := map[string]int{}
	if ents, err := os.ReadDir(o.agentsDir()); err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			p := filepath.Join(o.agentsDir(), e.Name())
			if isManagedFile(p) {
				st.ManagedAgents = append(st.ManagedAgents, name)
				if b, err := os.ReadFile(p); err == nil {
					if mv := frontmatterValue(string(b), "model"); mv != "" {
						models[mv]++
					}
				}
			} else {
				st.UserAgents = append(st.UserAgents, name)
			}
		}
	}
	best := 0
	for m, n := range models {
		if n > best || (n == best && m < st.SubagentModel) {
			st.SubagentModel, best = m, n
		}
	}
	if saved, ok, err := LoadSavedHostConfig(o.StateDir, "opencode"); err == nil && ok {
		st.ForceModel = saved.ForceModel
	}
	st.Extra["audit"] = "unavailable: OpenCode sessions are SQLite, which the main binary has no driver for"
	return st, nil
}

// Audit reports nothing, honestly: see the type comment.
func (o *OpenCodeAdapter) Audit(days int) (AuditReport, error) {
	return AuditReport{Host: "opencode", Days: days, MainModels: map[string]*ModelUsage{}, SubagentModels: map[string]*ModelUsage{},
		AgentCallsByModel: map[string]int{}, AgentCallsByType: map[string]int{}}, nil
}
