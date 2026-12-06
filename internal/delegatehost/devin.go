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

const (
	// DevinRoutingHookCmd carries --host devin per ADR 2026-11-28-devin-double-hook.
	DevinRoutingHookCmd = ClaudeRoutingHookCmd + " --host devin"
)

// DevinAdapter manages host-native model preferences & routing hooks for Devin CLI.
type DevinAdapter struct {
	DevinConfigDir string // default: ~/.config/devin
	StateDir       string // default: $CTX_OPTIMIZE_STATE_DIR or ~/ctxoptimize
	SkipCLIDiscov  bool   // true in unit tests to avoid shelling out to `devin models`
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
		SubagentFiles: false,
		SubagentEnv:   false,
		Hooks:         true,
		Skills:        true,
		FamilyModels:  true,
		AuditLogs:     false,
	}
}

func (d *DevinAdapter) configPath() string { return filepath.Join(d.DevinConfigDir, "config.json") }
func (d *DevinAdapter) ledgerPath() string {
	return filepath.Join(d.StateDir, "delegate-host-devin.json")
}

func (d *DevinAdapter) Detect() (HostInfo, error) {
	_, err := os.Stat(d.configPath())
	return HostInfo{
		Name:       "devin",
		Installed:  err == nil,
		ConfigPath: d.configPath(),
	}, nil
}

func (d *DevinAdapter) DefaultConfig() HostConfig {
	return HostConfig{
		Enabled:               true,
		InstallHook:           true,
		PreferredFamilyModels: map[string]string{},
		Roles:                 map[string]RoleConfig{},
	}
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

	// 2. SessionStart --host devin hook (exact dedupe)
	if cfg.InstallHook {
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

	newBytes, err := marshalCanonicalJSON(devinCfg)
	if err != nil {
		return rep, err
	}
	cfgChanged := !exists || !bytes.Equal(origBytes, newBytes)
	if cfgChanged {
		rep.RestartRequired = true
		rep.RestartReason = "Devin config.json changed — start a new Devin session to pick up updated hooks/models."
	}
	if dryRun {
		return rep, nil
	}
	if cfgChanged {
		if err := writeFileAtomic(d.configPath(), newBytes, 0o600); err != nil {
			return rep, err
		}
	}
	return rep, saveLedger(d.ledgerPath(), ledger)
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
	if exists && removeSessionStartHook(devinCfg, ClaudeHookEvent, DevinRoutingHookCmd) {
		rep.Changed = true
		rep.Actions = append(rep.Actions, ChangeAction{
			Target:  d.configPath(),
			Op:      "delete",
			Summary: fmt.Sprintf("remove %s hook %q", ClaudeHookEvent, DevinRoutingHookCmd),
		})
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
			rep.RestartReason = "Devin config.json changed — start a new Devin session to pick up the removal."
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
