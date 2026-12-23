package delegatehost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// DevinRoutingHookCmd carries --host devin per ADR 2026-11-28-devin-double-hook.
	DevinRoutingHookCmd = ClaudeRoutingHookCmd + " --host devin"
)

// DevinAdapter manages host-native model preferences & routing hooks for Devin CLI.
type DevinAdapter struct {
	DevinConfigDir string // default: ~/.config/devin
	StateDir       string // default: $CTX_OPTIMIZE_STATE_DIR or ~/ctxoptimize
	SkipCLIDiscov  bool   // true in unit tests to avoid shelling out to `devin models`

	modelsFn func() ([]ModelOption, error)           // test seam: replaces DiscoverModels in the default-model pick
	doctorFn func() (status, detail string, ok bool) // test seam: replaces `devin doctor --json`
}

func NewDevinAdapter() (*DevinAdapter, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cfgDir := filepath.Join(home, ".config", "devin")
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		cfgDir = filepath.Join(xdg, "devin")
	}
	stateDir := os.Getenv("CTX_OPTIMIZE_STATE_DIR")
	if stateDir == "" {
		stateDir = filepath.Join(home, "ctxoptimize")
	}
	return &DevinAdapter{
		DevinConfigDir: cfgDir,
		StateDir:       stateDir,
	}, nil
}

func (d *DevinAdapter) Name() string { return "devin" }

func (d *DevinAdapter) Capabilities() HostCaps {
	return HostCaps{
		SubagentFiles: true, // ADR 2026-12-06-devin-routing-shunt: managed ctx-*.md in <config>/agents
		SubagentEnv:   false,
		Hooks:         true,
		Skills:        true,
		FamilyModels:  true,
		AuditLogs:     false,
	}
}

func (d *DevinAdapter) configPath() string { return filepath.Join(d.DevinConfigDir, "config.json") }
func (d *DevinAdapter) agentsDir() string  { return filepath.Join(d.DevinConfigDir, "agents") }
func (d *DevinAdapter) agentPath(name string) string {
	return filepath.Join(d.agentsDir(), name+".md")
}
func (d *DevinAdapter) ledgerPath() string {
	return filepath.Join(d.StateDir, "delegate-host-devin.json")
}

func (d *DevinAdapter) Detect() (HostInfo, error) {
	_, err := os.Stat(d.configPath())
	return HostInfo{
		Name:       "devin",
		Installed:  err == nil,
		ConfigPath: d.configPath(),
		AgentsDir:  d.agentsDir(),
	}, nil
}

// DefaultConfig reuses the four role prompts of the Claude adapter (the roles are the product,
// not the host) and leaves every model and effort empty: Devin's model ids depend on the plan
// and org policy, so none is guessed. A role with no model runs on Devin's own default
// subagent model (cheap, router-chosen, and agent.subagent_model if the user set it).
func (d *DevinAdapter) DefaultConfig() HostConfig {
	base := (&ClaudeAdapter{}).DefaultConfig()
	roles := map[string]RoleConfig{}
	for name, rc := range base.Roles {
		rc.Model, rc.Effort = "", ""
		roles[name] = rc
	}
	return HostConfig{
		Enabled:               true,
		InstallHook:           true,
		InstallAgents:         true,
		PreferredFamilyModels: map[string]string{},
		Roles:                 roles,
	}
}

// modelFor is the model written into a role: ForceModel overrides every role with the
// default; otherwise the role's own choice, then the default the user chose, then (autoModel)
// the model discovered for this account, or none.
func (d *DevinAdapter) modelFor(cfg HostConfig, rc RoleConfig, autoModel string) string {
	if cfg.ForceModel && cfg.SubagentModel != "" {
		return cfg.SubagentModel
	}
	if rc.Model != "" {
		return rc.Model
	}
	if cfg.SubagentModel != "" {
		return cfg.SubagentModel
	}
	return autoModel
}

// autoSubagentModel is the model a role gets when the user chose none. Verified on Devin
// 3000.16.16 (free plan): a custom subagent with NO model: line failed ("no API providers are
// available", the server-side router found none) while the same profile worked with a pinned
// model or once agent.subagent_model was set. So: when the user's config already pins
// agent.subagent_model, write nothing (Devin applies it to every model-less profile); otherwise
// pick, from the models Devin lists for THIS account (never a hard-coded id), the cheapest
// recommended one: free and "-low" first, then free, then budget "-low", then balanced
// "-medium". None found: write nothing and let the report say so.
func (d *DevinAdapter) autoSubagentModel() (model, note string) {
	if cfgMap, exists, err := readSettingsMap(d.configPath()); err == nil && exists {
		if ag, ok := cfgMap["agent"].(map[string]any); ok {
			if m, _ := ag["subagent_model"].(string); m != "" {
				return "", ""
			}
		}
	}
	list := d.DiscoverModels
	if d.modelsFn != nil {
		list = d.modelsFn
	}
	models, err := list()
	if err != nil {
		return "", "warning: could not list Devin models; the workers have no pinned model (Devin's default subagent model may fail on some plans)"
	}
	best, bestRank := "", 99
	for _, m := range models {
		if !m.Recommended || m.Kind != "exact" {
			continue
		}
		rank := 99
		low := strings.HasSuffix(m.ID, "-low")
		switch {
		case m.Tier == "free" && low:
			rank = 0
		case m.Tier == "free":
			rank = 1
		case m.Tier == "budget" && low:
			rank = 2
		case m.Tier == "balanced":
			rank = 3
		}
		if rank < bestRank || (rank == bestRank && m.ID < best) {
			best, bestRank = m.ID, rank
		}
	}
	if best == "" {
		return "", "warning: no recommended Devin model found for this account; the workers have no pinned model (pass --subagent-model <id>, see: ctx-optimize delegate devin models)"
	}
	return best, ""
}

// planSubagentModel decides and applies agent.subagent_model (ADR 2026-12-06-devin-routing-shunt;
// verified live: a model-less custom subagent fails on a plan whose router finds no provider, and works
// once agent.subagent_model is set). Rules: an explicit choice (--subagent-model) is written; a value the
// user set themselves is never touched; a value we set earlier stays; otherwise the discovered pick
// (auto) is written. The previous value is kept in the ledger so off restores it. Returns the model the
// role files should pin ("" when the user's own value stays and applies on its own).
func (d *DevinAdapter) planSubagentModel(devinCfg map[string]any, ledger *StateLedger, cfg HostConfig, auto string, rep *ChangeReport) string {
	ag, _ := devinCfg["agent"].(map[string]any)
	if ag == nil {
		ag = map[string]any{}
	}
	cur, _ := ag["subagent_model"].(string)
	managed := ledger.SubagentModelBackup != nil
	want := ""
	switch {
	case cfg.SubagentModel != "":
		want = cfg.SubagentModel
	case managed:
		want = cur // ours from an earlier run: keep unless the user changed it
		if want == "" {
			want = auto
		}
	case cur != "":
		return "" // the user's own pick: leave it, write no model line
	default:
		want = auto
	}
	if want == "" {
		return ""
	}
	if !managed {
		bk := EnvBackup{Existed: cur != ""}
		if cur != "" {
			bk.Value = cur
		}
		ledger.SubagentModelBackup = &bk
	}
	ledger.SubagentModelSet = want
	if cur != want {
		ag["subagent_model"] = want
		devinCfg["agent"] = ag
		rep.Changed = true
		rep.Actions = append(rep.Actions, ChangeAction{Target: d.configPath(), Op: "update",
			Summary: fmt.Sprintf("set agent.subagent_model=%q (Devin's custom subagents are experimental; off restores the previous value)", want)})
	}
	return want
}

// restoreSubagentModel puts agent.subagent_model back, but only while it still holds what we set.
func (d *DevinAdapter) restoreSubagentModel(devinCfg map[string]any, ledger *StateLedger, rep *ChangeReport) {
	bk := ledger.SubagentModelBackup
	if bk == nil {
		return
	}
	ag, _ := devinCfg["agent"].(map[string]any)
	if ag != nil {
		cur, had := ag["subagent_model"].(string)
		switch {
		case had && cur == ledger.SubagentModelSet && bk.Existed:
			ag["subagent_model"] = bk.Value
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{Target: d.configPath(), Op: "update", Summary: fmt.Sprintf("restore agent.subagent_model=%q", bk.Value)})
		case had && cur == ledger.SubagentModelSet:
			delete(ag, "subagent_model")
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{Target: d.configPath(), Op: "delete", Summary: "remove agent.subagent_model"})
		case had:
			rep.Actions = append(rep.Actions, ChangeAction{Target: d.configPath(), Op: "noop", Summary: fmt.Sprintf("agent.subagent_model=%q was changed since ctx-optimize set it: left as is", cur)})
		}
		if len(ag) == 0 {
			delete(devinCfg, "agent")
		}
	}
	ledger.SubagentModelBackup, ledger.SubagentModelSet = nil, ""
}

// doctorCheck runs `devin doctor --json` against THIS config dir and returns the "custom subagent
// profiles" check (status, detail). ok=false when devin is not runnable.
func (d *DevinAdapter) doctorCheck() (status, detail string, ok bool) {
	if d.doctorFn != nil {
		return d.doctorFn()
	}
	if d.SkipCLIDiscov {
		return "", "", false
	}
	path, err := exec.LookPath("devin")
	if err != nil {
		return "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "doctor", "--json")
	if filepath.Base(d.DevinConfigDir) == "devin" {
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+filepath.Dir(d.DevinConfigDir))
	}
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return "", "", false
	}
	var doc struct {
		Checks []struct {
			Check  string `json:"check"`
			Status string `json:"status"`
			Detail string `json:"detail"`
		} `json:"checks"`
	}
	if json.Unmarshal(out, &doc) != nil {
		return "", "", false
	}
	for _, c := range doc.Checks {
		if strings.Contains(strings.ToLower(c.Check), "subagent") {
			return c.Status, c.Detail, true
		}
	}
	return "", "", false
}

// needsAuto: does any enabled role end up with no model of the user's choosing?
func needsAuto(cfg HostConfig) bool {
	for _, rc := range cfg.Roles {
		if rc.Enabled && !(cfg.ForceModel && cfg.SubagentModel != "") && rc.Model == "" && cfg.SubagentModel == "" {
			return true
		}
	}
	return false
}

// devinTools maps a role's tool names (Claude spelling) to Devin's tool names (verified on
// 3000.16.16: read, grep, glob, exec, webfetch). Devin has no documented web-search tool name,
// so WebSearch folds into webfetch rather than being guessed; an unknown name is dropped (a
// list that matches none of the model's tools fails the subagent, so it is never the only entry).
// A read-only role with nothing mappable gets read, grep and glob; a role with no list at all
// (ctx-builder) gets none, which Devin reads as "all tools".
func devinTools(rc RoleConfig) []string {
	var out []string
	seen := map[string]bool{}
	add := func(a string) {
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	for _, t := range rc.Tools {
		switch strings.ToLower(t) {
		case "bash", "shell", "execute":
			add("exec")
		case "read":
			add("read")
		case "grep":
			add("grep")
		case "glob":
			add("glob")
		case "edit", "multiedit":
			add("edit")
		case "write":
			add("write")
		case "webfetch", "websearch", "web":
			add("webfetch")
		}
	}
	if len(out) == 0 && rc.ReadOnly {
		return []string{"read", "grep", "glob"}
	}
	return out
}

// renderDevinAgent writes one custom subagent file (agents/<name>.md): name, description,
// model only when chosen, allowed-tools only when the role is limited. The marker sits right
// after the frontmatter so install/uninstall never touch a user-authored file.
func renderDevinAgent(name string, rc RoleConfig, model string) []byte {
	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString("name: " + name + "\n")
	desc := rc.Description
	if desc == "" {
		desc = name
	}
	sb.WriteString("description: " + copilotQuoteYAML(desc) + "\n")
	if model != "" {
		sb.WriteString("model: " + model + "\n")
	}
	if tools := devinTools(rc); len(tools) > 0 {
		sb.WriteString("allowed-tools:\n")
		for _, t := range tools {
			sb.WriteString("  - " + t + "\n")
		}
	}
	sb.WriteString("---\n")
	sb.WriteString(ManagedMarker + "\n\n")
	sb.WriteString(strings.TrimSpace(rc.Prompt))
	sb.WriteString("\n")
	return []byte(sb.String())
}

// DiscoverModels inspects ~/.config/devin/config.json, user custom_models, and
// (when available) live `devin models` output. Zero hardcoded model versions.
func (d *DevinAdapter) DiscoverModels() ([]ModelOption, error) {
	seen := map[string]ModelOption{}

	if cfgMap, exists, err := readSettingsMap(d.configPath()); err == nil && exists {
		if ag, ok := cfgMap["agent"].(map[string]any); ok {
			if m, _ := ag["model"].(string); m != "" {
				seen[m] = ModelOption{ID: m, Kind: "exact", Source: "config", Recommended: true}
			}
			if pfm, ok := ag["preferred_family_models"].(map[string]any); ok {
				for fam, v := range pfm {
					if s, ok := v.(string); ok && s != "" {
						seen[s] = ModelOption{ID: s, Kind: "exact", ResolvesTo: "family:" + fam, Source: "config"}
					}
				}
			}
		}
	}

	if saved, ok, err := LoadSavedHostConfig(d.StateDir, "devin"); err == nil && ok {
		for _, cm := range saved.CustomModels {
			if cm.ID != "" {
				src := cm.Source
				if src == "" {
					src = "custom"
				}
				seen[cm.ID] = ModelOption{ID: cm.ID, Kind: "exact", Source: src, ResolvesTo: cm.ResolvesTo}
			}
		}
	}

	if !d.SkipCLIDiscov {
		if path, err := exec.LookPath("devin"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, path, "models").Output()
			if err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "  aliases:") {
						continue
					}
					fields := strings.Fields(line)
					if len(fields) == 0 {
						continue
					}
					id := fields[0]
					costHint, tier := parseDevinCostAndTier(line)
					rec := tier == "free" || (tier == "budget" && strings.HasSuffix(id, "-low")) || (tier == "balanced" && strings.HasSuffix(id, "-medium"))
					if existing, ok := seen[id]; ok {
						if existing.CostHint == "" {
							existing.CostHint = costHint
						}
						if existing.Tier == "" {
							existing.Tier = tier
						}
						seen[id] = existing
					} else {
						seen[id] = ModelOption{
							ID:          id,
							Kind:        "exact",
							Source:      "cli",
							CostHint:    costHint,
							Tier:        tier,
							Recommended: rec,
						}
					}
				}
			}
		}
	}

	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]ModelOption, 0, len(keys))
	for _, k := range keys {
		out = append(out, seen[k])
	}
	return out, nil
}

// Apply idempotently updates ~/.config/devin/config.json (preferred_family_models + SessionStart --host devin hook).
func (d *DevinAdapter) Apply(cfg HostConfig, dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "devin", DryRun: dryRun}

	devinCfg, exists, err := readSettingsMap(d.configPath())
	if err != nil {
		return rep, err
	}
	origBytes, _ := marshalCanonicalJSON(devinCfg)

	ledger, _, err := loadLedger(d.ledgerPath())
	if err != nil {
		return rep, err
	}
	ledger.Host = "devin"

	// 1. Optional preferred_family_models updates (ledger-backed)
	if len(cfg.PreferredFamilyModels) > 0 || len(ledger.ManagedEnv) > 0 {
		ag, _ := devinCfg["agent"].(map[string]any)
		if ag == nil {
			ag = map[string]any{}
		}
		pfm, _ := ag["preferred_family_models"].(map[string]any)
		if pfm == nil {
			pfm = map[string]any{}
		}
		allFams := map[string]bool{}
		for k := range cfg.PreferredFamilyModels {
			allFams[k] = true
		}
		for k := range ledger.ManagedEnv {
			allFams[k] = true
		}
		fams := make([]string, 0, len(allFams))
		for k := range allFams {
			fams = append(fams, k)
		}
		sort.Strings(fams)
		for _, fam := range fams {
			want, ok := cfg.PreferredFamilyModels[fam]
			if ok && want != "" {
				if _, tracked := ledger.ManagedEnv[fam]; !tracked {
					if prev, had := pfm[fam]; had {
						ledger.ManagedEnv[fam] = EnvBackup{Existed: true, Value: fmt.Sprint(prev)}
					} else {
						ledger.ManagedEnv[fam] = EnvBackup{Existed: false}
					}
				}
				if cur, _ := pfm[fam].(string); cur != want {
					pfm[fam] = want
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{
						Target:  d.configPath(),
						Op:      "update",
						Summary: fmt.Sprintf("set agent.preferred_family_models.%s=%q", fam, want),
					})
				}
			} else if bk, tracked := ledger.ManagedEnv[fam]; tracked {
				if bk.Existed {
					pfm[fam] = bk.Value
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{
						Target:  d.configPath(),
						Op:      "update",
						Summary: fmt.Sprintf("restore agent.preferred_family_models.%s=%q", fam, bk.Value),
					})
				} else if _, had := pfm[fam]; had {
					delete(pfm, fam)
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{
						Target:  d.configPath(),
						Op:      "delete",
						Summary: fmt.Sprintf("remove agent.preferred_family_models.%s", fam),
					})
				}
				delete(ledger.ManagedEnv, fam)
			}
		}
		if len(pfm) > 0 {
			ag["preferred_family_models"] = pfm
			devinCfg["agent"] = ag
		}
	}

	// 2. SessionStart --host devin hook (exact dedupe). The pointer tells the model to route to the ctx-* workers, so with
	// subagents_enabled:false (no workers will be written) it is neither installed nor removed: "report it and change nothing".
	subDisabled := false
	if v, ok := devinCfg["subagents_enabled"].(bool); ok && !v {
		subDisabled = true
	}
	if subDisabled {
		// left exactly as found
	} else if cfg.InstallHook {
		if upsertSessionStartHook(devinCfg, ClaudeHookEvent, "", DevinRoutingHookCmd, 5) {
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{
				Target:  d.configPath(),
				Op:      "update",
				Summary: fmt.Sprintf("install %s hook %q", ClaudeHookEvent, DevinRoutingHookCmd),
			})
		}
		ledger.HookInstalled = true
	} else if ledger.HookInstalled {
		if removeSessionStartHook(devinCfg, ClaudeHookEvent, DevinRoutingHookCmd) {
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{
				Target:  d.configPath(),
				Op:      "delete",
				Summary: fmt.Sprintf("remove %s hook %q", ClaudeHookEvent, DevinRoutingHookCmd),
			})
		}
		ledger.HookInstalled = false
	}

	// 3. Managed worker files (ADR 2026-12-06-devin-routing-shunt): agents/ctx-*.md, user level only,
	// plus agent.subagent_model (ledger-backed). Devin custom subagents are EXPERIMENTAL (Devin docs).
	subagentsOff := false
	if v, ok := devinCfg["subagents_enabled"].(bool); ok && !v {
		subagentsOff = true
		rep.Actions = append(rep.Actions, ChangeAction{Target: d.configPath(), Op: "noop",
			Summary: "warning: subagents_enabled is false in Devin's config, so Devin's custom subagents (experimental) are off: no worker files written and agent.subagent_model left alone. Set it to true (or remove it) and run delegate devin on again."})
	}
	roleNames := make([]string, 0, len(cfg.Roles))
	for name := range cfg.Roles {
		roleNames = append(roleNames, name)
	}
	sort.Strings(roleNames)
	plannedWrites := map[string][]byte{}
	var plannedDeletes, nextAgents []string
	agentChanged := false
	if subagentsOff {
		cfg.InstallAgents = false
		ledger.ManagedAgents = append([]string(nil), ledger.ManagedAgents...) // untouched: "report it and change nothing"
	}
	if cfg.InstallAgents {
		auto := ""
		if needsAuto(cfg) {
			var note string
			auto, note = d.autoSubagentModel()
			if note != "" {
				rep.Actions = append(rep.Actions, ChangeAction{Target: d.agentsDir(), Op: "noop", Summary: note})
			}
		}
		if m := d.planSubagentModel(devinCfg, &ledger, cfg, auto, &rep); m != "" {
			auto = m
		}
		for _, name := range roleNames {
			rc := cfg.Roles[name]
			path := d.agentPath(name)
			if !rc.Enabled {
				if isManagedFile(path) {
					plannedDeletes = append(plannedDeletes, path)
					agentChanged = true
					rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "delete", Summary: "remove disabled managed agent " + name})
				}
				continue
			}
			model := d.modelFor(cfg, rc, auto)
			want := renderDevinAgent(name, rc, model)
			shown := model
			if shown == "" {
				shown = "Devin's subagent_model / default"
			}
			existing, err := os.ReadFile(path)
			switch {
			case err == nil:
				if !strings.Contains(string(existing), ManagedMarker) && !cfg.ForceOverwrite {
					return rep, fmt.Errorf("refusing to overwrite user-authored agent %s (missing %s marker)", path, ManagedMarker)
				}
				if !bytes.Equal(existing, want) {
					plannedWrites[path] = want
					agentChanged = true
					rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "update", Summary: fmt.Sprintf("update agent %s (model=%s) [experimental: Devin custom subagent]", name, shown)})
				}
			case os.IsNotExist(err):
				plannedWrites[path] = want
				agentChanged = true
				rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "create", Summary: fmt.Sprintf("create agent %s (model=%s) [experimental: Devin custom subagent]", name, shown)})
			default:
				return rep, err
			}
			nextAgents = append(nextAgents, name)
		}
	}
	if !cfg.InstallAgents && !subagentsOff {
		d.restoreSubagentModel(devinCfg, &ledger, &rep)
	}
	keep := map[string]bool{}
	for _, n := range nextAgents {
		keep[n] = true
	}
	for _, old := range ledger.ManagedAgents {
		if subagentsOff {
			break
		}
		if !keep[old] {
			if p := d.agentPath(old); isManagedFile(p) {
				plannedDeletes = append(plannedDeletes, p)
				agentChanged = true
				rep.Actions = append(rep.Actions, ChangeAction{Target: p, Op: "delete", Summary: "remove stale managed agent " + old})
			}
		}
	}
	if !subagentsOff {
		ledger.ManagedAgents = nextAgents
	}
	if agentChanged {
		rep.Changed = true
	}

	newBytes, err := marshalCanonicalJSON(devinCfg)
	if err != nil {
		return rep, err
	}
	cfgChanged := !exists || !bytes.Equal(origBytes, newBytes)
	if cfgChanged || agentChanged {
		rep.RestartRequired = true
		rep.RestartReason = "Devin loads hooks and custom subagents when a session starts — start a new Devin session to pick up the change."
	}
	if dryRun {
		return rep, nil
	}
	if cfgChanged {
		if err := writeFileAtomic(d.configPath(), newBytes, 0o600); err != nil {
			return rep, err
		}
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
	if err := saveLedger(d.ledgerPath(), ledger); err != nil {
		return rep, err
	}
	if agentChanged && cfg.InstallAgents {
		// Verify what Devin itself loaded (devin doctor --json reports loaded custom profiles and parse errors).
		if status, detail, ok := d.doctorCheck(); ok {
			missing := ""
			for _, n := range nextAgents {
				if !strings.Contains(detail, n) {
					missing += " " + n
				}
			}
			switch {
			case status != "pass":
				rep.Actions = append(rep.Actions, ChangeAction{Target: d.agentsDir(), Op: "noop", Summary: fmt.Sprintf("warning: devin doctor reports the custom subagent profiles as %q: %s", status, detail)})
			case missing != "":
				rep.Actions = append(rep.Actions, ChangeAction{Target: d.agentsDir(), Op: "noop", Summary: fmt.Sprintf("warning: devin doctor does not list these profiles yet:%s (%s)", missing, detail)})
			default:
				rep.Actions = append(rep.Actions, ChangeAction{Target: d.agentsDir(), Op: "noop", Summary: "verified with devin doctor --json: " + detail})
			}
		}
	}
	return rep, nil
}

func (d *DevinAdapter) Remove(dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "devin", DryRun: dryRun}
	ledger, hasLedger, err := loadLedger(d.ledgerPath())
	if err != nil {
		return rep, err
	}
	devinCfg, exists, err := readSettingsMap(d.configPath())
	if err != nil {
		return rep, err
	}
	origBytes, _ := marshalCanonicalJSON(devinCfg)

	if exists && len(ledger.ManagedEnv) > 0 {
		if ag, ok := devinCfg["agent"].(map[string]any); ok {
			if pfm, ok := ag["preferred_family_models"].(map[string]any); ok {
				for fam, bk := range ledger.ManagedEnv {
					if bk.Existed {
						if cur, _ := pfm[fam].(string); cur != bk.Value {
							pfm[fam] = bk.Value
							rep.Changed = true
							rep.Actions = append(rep.Actions, ChangeAction{
								Target:  d.configPath(),
								Op:      "update",
								Summary: fmt.Sprintf("restore agent.preferred_family_models.%s=%q", fam, bk.Value),
							})
						}
					} else if _, had := pfm[fam]; had {
						delete(pfm, fam)
						rep.Changed = true
						rep.Actions = append(rep.Actions, ChangeAction{
							Target:  d.configPath(),
							Op:      "delete",
							Summary: fmt.Sprintf("remove agent.preferred_family_models.%s", fam),
						})
					}
				}
			}
		}
	}
	if exists {
		d.restoreSubagentModel(devinCfg, &ledger, &rep)
	}
	if exists && removeSessionStartHook(devinCfg, ClaudeHookEvent, DevinRoutingHookCmd) {
		rep.Changed = true
		rep.Actions = append(rep.Actions, ChangeAction{
			Target:  d.configPath(),
			Op:      "delete",
			Summary: fmt.Sprintf("remove %s hook %q", ClaudeHookEvent, DevinRoutingHookCmd),
		})
	}

	agentChanged := false
	for _, name := range ledger.ManagedAgents {
		path := d.agentPath(name)
		if !isManagedFile(path) {
			continue
		}
		agentChanged = true
		rep.Changed = true
		rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "delete", Summary: "remove managed agent " + name})
		if !dryRun {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return rep, err
			}
		}
	}
	if agentChanged {
		rep.RestartRequired = true
		rep.RestartReason = "Devin config.json or its agents changed — start a new Devin session to pick up the removal."
	}

	var newBytes []byte
	cfgChanged := false
	if exists {
		newBytes, err = marshalCanonicalJSON(devinCfg)
		if err != nil {
			return rep, err
		}
		cfgChanged = !bytes.Equal(origBytes, newBytes)
		if cfgChanged {
			rep.RestartRequired = true
			rep.RestartReason = "Devin config.json or its agents changed — start a new Devin session to pick up the removal."
		}
	}
	if dryRun {
		return rep, nil
	}
	if cfgChanged {
		if err := writeFileAtomic(d.configPath(), newBytes, 0o600); err != nil {
			return rep, err
		}
	}
	if hasLedger {
		_ = os.Remove(d.ledgerPath())
	}
	return rep, nil
}

func (d *DevinAdapter) Status() (HostStatus, error) {
	info, _ := d.Detect()
	st := HostStatus{
		Host:      "devin",
		Installed: info.Installed,
		Extra:     map[string]string{},
	}
	if devinCfg, exists, err := readSettingsMap(d.configPath()); err == nil && exists {
		if ag, ok := devinCfg["agent"].(map[string]any); ok {
			st.MainModel, _ = ag["model"].(string)
			if pfm, ok := ag["preferred_family_models"].(map[string]any); ok {
				for k, v := range pfm {
					st.Extra["family:"+k] = fmt.Sprint(v)
				}
			}
		}
		st.HookInstalled = hasHook(devinCfg, ClaudeHookEvent, DevinRoutingHookCmd)
	}
	st.ManagedAgents, st.UserAgents = []string{}, []string{}
	if v, ok := devinCfgForStatus(d); ok {
		st.Extra["subagent_model"] = v
	}
	models := map[string]int{}
	if ents, err := os.ReadDir(d.agentsDir()); err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			path := filepath.Join(d.agentsDir(), e.Name())
			if isManagedFile(path) {
				st.ManagedAgents = append(st.ManagedAgents, name)
				if b, err := os.ReadFile(path); err == nil {
					if mv := copilotFrontmatter(string(b), "model"); mv != "" {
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
	// Workers written without a model run on agent.subagent_model (ADR 2026-12-23-fewer-calls).
	if v := st.Extra["subagent_model"]; st.SubagentModel != "" {
		st.SubagentModelSource = "worker files"
		if v != "" && v != st.SubagentModel {
			st.SubagentModelSource += "; agent.subagent_model=" + v
		}
	} else if v != "" {
		st.SubagentModel, st.SubagentModelSource = v, "agent.subagent_model"
	}
	if len(st.ManagedAgents) > 0 {
		st.Warnings = append(st.Warnings, "note: Devin custom subagents are experimental (Devin docs); the worker files and agent.subagent_model are ctx-optimize-managed")
	}
	if m, _, err := readSettingsMap(d.configPath()); err == nil {
		if v, ok := m["subagents_enabled"].(bool); ok && !v {
			st.Warnings = append(st.Warnings, "subagents_enabled is false in Devin's config: custom subagents are off")
		}
	}
	if saved, ok, err := LoadSavedHostConfig(d.StateDir, "devin"); err == nil && ok {
		st.ForceModel = saved.ForceModel
	}
	st.DiscoveredModels, _ = d.DiscoverModels()
	return st, nil
}

func (d *DevinAdapter) Audit(days int) (AuditReport, error) {
	return AuditReport{Host: "devin", Days: days}, fmt.Errorf("audit is not yet supported for devin (no local JSONL transcript format)")
}

func parseDevinCostAndTier(line string) (string, string) {
	i := strings.Index(line, "[")
	j := strings.LastIndex(line, "]")
	if i < 0 || j <= i {
		return "", ""
	}
	bracket := strings.TrimSpace(line[i+1 : j])
	lower := strings.ToLower(bracket)
	if strings.Contains(lower, "free") {
		return bracket, "free"
	}
	// Parse first "$<num>" as input price per 1M tokens to classify cost tier.
	if k := strings.Index(bracket, "$"); k >= 0 {
		numStr := ""
		for _, ch := range bracket[k+1:] {
			if (ch >= '0' && ch <= '9') || ch == '.' {
				numStr += string(ch)
			} else {
				break
			}
		}
		var price float64
		if _, err := fmt.Sscanf(numStr, "%f", &price); err == nil {
			switch {
			case price <= 0.5:
				return bracket, "budget"
			case price <= 3.0:
				return bracket, "balanced"
			default:
				return bracket, "frontier"
			}
		}
	}
	return bracket, ""
}

func devinCfgForStatus(d *DevinAdapter) (string, bool) {
	m, exists, err := readSettingsMap(d.configPath())
	if err != nil || !exists {
		return "", false
	}
	ag, _ := m["agent"].(map[string]any)
	v, _ := ag["subagent_model"].(string)
	return v, v != ""
}
