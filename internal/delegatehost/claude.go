package delegatehost

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	ClaudeRoutingHookCmd = "ctx-optimize hook routing-pointer"
	ClaudeHookEvent      = "SessionStart"
	ClaudeHookMatcher    = "startup|resume|compact"

	// Fixed-text, cache-safe pointer (#35 cache finding: no dynamic variables).
	FixedRoutingPointer = "ctx-optimize-routing: Tier0=.ctxoptimize direct | Tier1=ctx-scout(haiku)/ctx-builder(sonnet) | Tier2=parallel independent | Tier3=workflow(5+ files); 4-field brief; escalate to opus only on failure."
)

// ClaudeAdapter manages host-native subagent delegation for Claude Code CLI.
type ClaudeAdapter struct {
	ClaudeDir string // default: $CLAUDE_CONFIG_DIR or ~/.claude
	StateDir  string // default: $CTX_OPTIMIZE_STATE_DIR or ~/ctxoptimize
}

// NewClaudeAdapter creates a ClaudeAdapter pointed at CLAUDE_CONFIG_DIR (if set)
// or ~/.claude, and CTX_OPTIMIZE_STATE_DIR (if set) or ~/ctxoptimize.
func NewClaudeAdapter() (*ClaudeAdapter, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	claudeDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if claudeDir == "" {
		claudeDir = filepath.Join(home, ".claude")
	}
	stateDir := os.Getenv("CTX_OPTIMIZE_STATE_DIR")
	if stateDir == "" {
		stateDir = filepath.Join(home, "ctxoptimize")
	}
	return &ClaudeAdapter{
		ClaudeDir: claudeDir,
		StateDir:  stateDir,
	}, nil
}

func (c *ClaudeAdapter) Name() string { return "claude" }

func (c *ClaudeAdapter) Capabilities() HostCaps {
	return HostCaps{
		SubagentFiles: true,
		SubagentEnv:   true,
		Hooks:         true,
		Skills:        true,
		FamilyModels:  false,
		AuditLogs:     true,
	}
}

func (c *ClaudeAdapter) settingsPath() string { return filepath.Join(c.ClaudeDir, "settings.json") }
func (c *ClaudeAdapter) agentsDir() string    { return filepath.Join(c.ClaudeDir, "agents") }
func (c *ClaudeAdapter) projectsDir() string  { return filepath.Join(c.ClaudeDir, "projects") }

func (c *ClaudeAdapter) Detect() (HostInfo, error) {
	_, err := os.Stat(c.ClaudeDir)
	return HostInfo{
		Name:       "claude",
		Installed:  err == nil,
		ConfigPath: c.settingsPath(),
		AgentsDir:  c.agentsDir(),
	}, nil
}

// DefaultConfig returns the Anthropic + CASTER/CadTopo tiered defaults using
// stable family aliases (never hardcoded version numbers).
func (c *ClaudeAdapter) DefaultConfig() HostConfig {
	return HostConfig{
		Enabled:             true,
		SubagentModel:       "sonnet",
		SubagentEffort:      "medium",
		ForceModel:          false,
		InstallAgents:       true,
		InstallHook:         true,
		WarnInvertedAdvisor: true,
		Roles: map[string]RoleConfig{
			"ctx-scout": {
				Enabled:     true,
				Model:       "haiku",
				Effort:      "low",
				ReadOnly:    true,
				Description: "Fast read-only codebase search, symbol lookup, and log compression. Runs ctx-optimize first.",
				Tools:       []string{"Bash", "Read", "Glob", "Grep"},
				Prompt: `You are a fast read-only scout. Search is compression: absorb noisy output here and return a concise file:line brief.

1. If .ctxoptimize/ exists in the repo, ALWAYS run a ctx-optimize CLI verb first (query, card, affected, hubs, search) before Grep/Read.
2. Never edit files or run mutating commands.
3. Batch independent read/search calls in parallel.
4. Return only verified file:line citations and key facts.`,
			},
			"ctx-builder": {
				Enabled:     true,
				Model:       "sonnet",
				Effort:      "medium",
				ReadOnly:    false,
				Description: "Implements bounded specs, refactors, and tests. Runs ctx-optimize change-plan before editing.",
				Prompt: `You are a focused implementation worker executing a bounded spec from the lead orchestrator.

1. If .ctxoptimize/ exists, run ` + "`ctx-optimize change-plan <symbol> --json`" + ` before editing.
2. Stay strictly within the objective and file boundaries given to you.
3. Run the relevant build/test suite and report exact pass/fail output.
4. If blocked or uncertain on architecture, stop and report back rather than guessing.`,
			},
			"ctx-researcher": {
				Enabled:     true,
				Model:       "sonnet",
				Effort:      "low",
				ReadOnly:    true,
				Description: "Parallel web and documentation researcher. Starts wide then narrows; prefers primary sources.",
				Tools:       []string{"WebSearch", "WebFetch", "Read"},
				Prompt: `You are a research specialist.

1. Start with short, broad queries to map the landscape, then narrow down.
2. Prefer primary sources (official docs, specs, papers, source repos) over SEO summaries.
3. Issue independent searches/fetches in parallel.
4. Return a concise, cited brief with URLs and exact facts.`,
			},
			"ctx-verifier": {
				Enabled:     true,
				Model:       "sonnet",
				Effort:      "high",
				ReadOnly:    true,
				Description: "Independent adversarial reviewer: runs tests, ctx-optimize verify, and diff checks.",
				Tools:       []string{"Bash", "Read", "Glob", "Grep"},
				Prompt: `You are an independent adversarial verifier (never trust self-reported passes).

1. Inspect the actual diff and run tests/checks directly.
2. If .ctxoptimize/ exists, run ` + "`ctx-optimize verify`" + ` on cited symbols/ranges.
3. Return a crisp PASS / FIX / BLOCK verdict with concrete file:line evidence.`,
			},
		},
	}
}

// DiscoverModels dynamically discovers available Claude models from:
// 1) Stable family aliases (opus, sonnet, haiku, fable, inherit)
// 2) ~/.claude/settings.json (modelSettings, availableModels)
// 3) Recent ~/.claude/projects/**/*.jsonl (up to 40 most recent files)
// Zero version numbers are hardcoded.
func (c *ClaudeAdapter) DiscoverModels() ([]ModelOption, error) {
	exactSeen := map[string]string{} // modelID -> source

	if data, err := os.ReadFile(c.settingsPath()); err == nil {
		var raw map[string]any
		if json.Unmarshal(data, &raw) == nil {
			if ms, ok := raw["modelSettings"].(map[string]any); ok {
				for k := range ms {
					if strings.HasPrefix(k, "claude-") {
						exactSeen[k] = "settings"
					}
				}
			}
			if am, ok := raw["availableModels"].([]any); ok {
				for _, v := range am {
					if s, ok := v.(string); ok && s != "" {
						exactSeen[s] = "settings"
					}
				}
			}
			// AWS Bedrock / Vertex / custom provider mappings in settings.json env
			if envMap, ok := raw["env"].(map[string]any); ok {
				for _, ek := range []string{"ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_MODEL"} {
					if s, ok := envMap[ek].(string); ok && s != "" {
						exactSeen[s] = "provider-env"
					}
				}
			}
		}
	}

	// Merge any user-configured custom models (e.g. AWS Bedrock ARNs, Vertex IDs, future v6 IDs)
	if saved, ok, err := LoadSavedHostConfig(c.StateDir, "claude"); err == nil && ok {
		for _, cm := range saved.CustomModels {
			if cm.ID != "" {
				src := cm.Source
				if src == "" {
					src = "custom"
				}
				exactSeen[cm.ID] = src
			}
		}
	}

	recent := collectRecentJSONL(c.projectsDir(), 30*24*time.Hour, 40)
	for _, p := range recent {
		for _, m := range extractModelsFromJSONL(p) {
			if _, exists := exactSeen[m]; !exists {
				exactSeen[m] = "logs"
			}
		}
	}

	familyLatest := map[string]string{}
	exactIDs := make([]string, 0, len(exactSeen))
	for id := range exactSeen {
		exactIDs = append(exactIDs, id)
	}
	sort.Strings(exactIDs)
	for _, id := range exactIDs {
		lower := strings.ToLower(id)
		for _, fam := range []string{"opus", "sonnet", "haiku", "fable"} {
			if strings.Contains(lower, fam) {
				familyLatest[fam] = id
			}
		}
	}

	// Only include aliases that actually resolve on this account/provider (plus inherit),
	// so we show only what's available instead of dumping unavailable families.
	type aliasMeta struct {
		id       string
		tier     string
		costHint string
		rec      bool
	}
	aliasDefs := []aliasMeta{
		{id: "opus", tier: "frontier", costHint: "Lead / Architect (highest reasoning)", rec: true},
		{id: "sonnet", tier: "balanced", costHint: "Builder / Verifier (balanced cost & quality)", rec: true},
		{id: "haiku", tier: "budget", costHint: "Scout / Search (fastest & lowest cost)", rec: true},
		{id: "fable", tier: "balanced", costHint: "Alternative reasoning family", rec: false},
	}
	options := make([]ModelOption, 0, len(aliasDefs)+1+len(exactIDs))
	for _, am := range aliasDefs {
		if resolved := familyLatest[am.id]; resolved != "" || len(exactIDs) == 0 {
			options = append(options, ModelOption{
				ID:          am.id,
				Kind:        "alias",
				ResolvesTo:  resolved,
				Source:      "alias",
				CostHint:    am.costHint,
				Tier:        am.tier,
				Recommended: am.rec,
			})
		}
	}
	options = append(options, ModelOption{
		ID:         "inherit",
		Kind:       "alias",
		ResolvesTo: "parent session model",
		Source:     "alias",
		CostHint:   "Matches main session model",
	})
	for _, id := range exactIDs {
		options = append(options, ModelOption{
			ID:     id,
			Kind:   "exact",
			Source: exactSeen[id],
			Tier:   inferClaudeTier(id),
		})
	}
	return options, nil
}

func inferClaudeTier(id string) string {
	l := strings.ToLower(id)
	switch {
	case strings.Contains(l, "haiku"):
		return "budget"
	case strings.Contains(l, "sonnet"):
		return "balanced"
	case strings.Contains(l, "opus"):
		return "frontier"
	default:
		return ""
	}
}

// Apply installs or updates Claude Code delegation config idempotently.
func (c *ClaudeAdapter) Apply(cfg HostConfig, dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "claude", DryRun: dryRun}

	settings, exists, err := readSettingsMap(c.settingsPath())
	if err != nil {
		return rep, err
	}
	origSettingsBytes, _ := marshalCanonicalJSON(settings)

	ledger, _, _, err := c.record()
	if err != nil {
		return rep, err
	}
	ledger.Host, ledger.ConfigDir = "claude", c.folder()

	// 1. Optional auto-fix for inverted advisorModel (e.g. fable under opus), backed up in ledger
	if cfg.FixInvertedAdvisor {
		mainModel, _ := settings["model"].(string)
		advModel, _ := settings["advisorModel"].(string)
		if isInvertedAdvisor(mainModel, advModel) {
			if ledger.AdvisorBackup == nil {
				ledger.AdvisorBackup = &EnvBackup{Existed: true, Value: advModel}
			}
			delete(settings, "advisorModel")
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{
				Target:  c.settingsPath(),
				Op:      "delete",
				Summary: fmt.Sprintf("remove inverted advisorModel=%q (weaker than model=%q)", advModel, mainModel),
			})
		}
	}

	// 2. Patch env keys
	envMap, _ := settings["env"].(map[string]any)
	if envMap == nil {
		envMap = map[string]any{}
	}

	desiredEnv := map[string]string{}
	if cfg.SubagentModel != "" {
		desiredEnv["CLAUDE_CODE_SUBAGENT_MODEL"] = cfg.SubagentModel
	}
	if cfg.SubagentEffort != "" {
		desiredEnv["CLAUDE_CODE_SUBAGENT_EFFORT"] = cfg.SubagentEffort
	}
	if cfg.ForceModel {
		desiredEnv["CLAUDE_CODE_SUBAGENT_MODEL_FORCE"] = "1"
	}
	// Merge optional provider env vars (e.g. AWS Bedrock / Vertex model mappings).
	// Never allow secret-looking keys here; only non-credential routing/provider vars.
	for k, v := range cfg.ProviderEnv {
		if k != "" && v != "" {
			desiredEnv[k] = v
		}
	}

	managedKeySet := map[string]bool{
		"CLAUDE_CODE_SUBAGENT_MODEL":       true,
		"CLAUDE_CODE_SUBAGENT_EFFORT":      true,
		"CLAUDE_CODE_SUBAGENT_MODEL_FORCE": true,
	}
	for k := range desiredEnv {
		managedKeySet[k] = true
	}
	for k := range ledger.ManagedEnv {
		managedKeySet[k] = true
	}
	managedKeys := make([]string, 0, len(managedKeySet))
	for k := range managedKeySet {
		managedKeys = append(managedKeys, k)
	}
	sort.Strings(managedKeys)
	for _, k := range managedKeys {
		want, shouldSet := desiredEnv[k]
		if shouldSet {
			if _, tracked := ledger.ManagedEnv[k]; !tracked {
				if prev, had := envMap[k]; had {
					ledger.ManagedEnv[k] = EnvBackup{Existed: true, Value: fmt.Sprint(prev)}
				} else {
					ledger.ManagedEnv[k] = EnvBackup{Existed: false}
				}
			}
			if cur, ok := envMap[k].(string); !ok || cur != want {
				envMap[k] = want
				rep.Changed = true
				rep.Actions = append(rep.Actions, ChangeAction{
					Target:  c.settingsPath(),
					Op:      "update",
					Summary: fmt.Sprintf("set env.%s=%q", k, want),
				})
			}
		} else if bk, tracked := ledger.ManagedEnv[k]; tracked {
			if bk.Existed {
				if cur, _ := envMap[k].(string); cur != bk.Value {
					envMap[k] = bk.Value
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{
						Target:  c.settingsPath(),
						Op:      "update",
						Summary: fmt.Sprintf("restore env.%s=%q", k, bk.Value),
					})
				}
			} else if _, had := envMap[k]; had {
				delete(envMap, k)
				rep.Changed = true
				rep.Actions = append(rep.Actions, ChangeAction{
					Target:  c.settingsPath(),
					Op:      "delete",
					Summary: fmt.Sprintf("remove env.%s", k),
				})
			}
			delete(ledger.ManagedEnv, k)
		}
	}
	if len(envMap) > 0 {
		settings["env"] = envMap
	}

	// 3. Patch SessionStart fixed-text routing hook (exact dedupe)
	if cfg.InstallHook {
		if upsertSessionStartHook(settings, ClaudeHookEvent, ClaudeHookMatcher, ClaudeRoutingHookCmd, 5) {
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{
				Target:  c.settingsPath(),
				Op:      "update",
				Summary: fmt.Sprintf("install %s hook %q", ClaudeHookEvent, ClaudeRoutingHookCmd),
			})
		}
		ledger.HookInstalled = true
	} else if ledger.HookInstalled {
		if removeSessionStartHook(settings, ClaudeHookEvent, ClaudeRoutingHookCmd) {
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{
				Target:  c.settingsPath(),
				Op:      "delete",
				Summary: fmt.Sprintf("remove %s hook %q", ClaudeHookEvent, ClaudeRoutingHookCmd),
			})
		}
		ledger.HookInstalled = false
	}

	// 4. Write managed subagent markdown files
	roleNames := make([]string, 0, len(cfg.Roles))
	for name := range cfg.Roles {
		roleNames = append(roleNames, name)
	}
	sort.Strings(roleNames)

	plannedWrites := map[string][]byte{}
	plannedDeletes := []string{}
	nextManagedAgents := []string{}

	if cfg.InstallAgents {
		for _, name := range roleNames {
			rc := cfg.Roles[name]
			agentPath := filepath.Join(c.agentsDir(), name+".md")
			if !rc.Enabled {
				if isManagedFile(agentPath) {
					plannedDeletes = append(plannedDeletes, agentPath)
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{
						Target:  agentPath,
						Op:      "delete",
						Summary: fmt.Sprintf("remove disabled managed agent %s", name),
					})
				}
				continue
			}

			desiredContent := renderAgentMarkdown(name, rc)
			existing, err := os.ReadFile(agentPath)
			if err == nil {
				if !strings.Contains(string(existing), ManagedMarker) && !cfg.ForceOverwrite {
					return rep, fmt.Errorf("refusing to overwrite user-authored agent %s (missing %s marker)", agentPath, ManagedMarker)
				}
				if !bytes.Equal(existing, desiredContent) {
					plannedWrites[agentPath] = desiredContent
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{
						Target:  agentPath,
						Op:      "update",
						Summary: fmt.Sprintf("update agent %s (model=%s, effort=%s)", name, rc.Model, rc.Effort),
					})
				}
			} else if os.IsNotExist(err) {
				plannedWrites[agentPath] = desiredContent
				rep.Changed = true
				rep.Actions = append(rep.Actions, ChangeAction{
					Target:  agentPath,
					Op:      "create",
					Summary: fmt.Sprintf("create agent %s (model=%s, effort=%s)", name, rc.Model, rc.Effort),
				})
			} else {
				return rep, err
			}
			nextManagedAgents = append(nextManagedAgents, name)
		}
	}

	nextSet := map[string]bool{}
	for _, n := range nextManagedAgents {
		nextSet[n] = true
	}
	for _, old := range ledger.ManagedAgents {
		if !nextSet[old] {
			p := filepath.Join(c.agentsDir(), old+".md")
			if isManagedFile(p) {
				plannedDeletes = append(plannedDeletes, p)
				rep.Changed = true
				rep.Actions = append(rep.Actions, ChangeAction{
					Target:  p,
					Op:      "delete",
					Summary: fmt.Sprintf("remove stale managed agent %s", old),
				})
			}
		}
	}
	ledger.ManagedAgents = nextManagedAgents

	newSettingsBytes, err := marshalCanonicalJSON(settings)
	if err != nil {
		return rep, err
	}
	settingsChanged := !exists || !bytes.Equal(origSettingsBytes, newSettingsBytes)
	if settingsChanged {
		rep.RestartRequired = true
		rep.RestartReason = "settings.json (env / SessionStart hook) changed — exit and restart Claude Code for active sessions to pick it up. (~/.claude/agents/ hot-reloads automatically.)"
	}

	if dryRun {
		return rep, nil
	}

	if settingsChanged {
		if err := writeFileAtomic(c.settingsPath(), newSettingsBytes, 0o644); err != nil {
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
	if err := c.keepOldRecord(); err != nil {
		return rep, err
	}
	if err := saveLedger(c.ledgerPath(), ledger); err != nil {
		return rep, err
	}
	return rep, nil
}

// Remove cleanly uninstalls all ctx-optimize-managed Claude delegation state.
func (c *ClaudeAdapter) Remove(dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "claude", DryRun: dryRun}

	ledger, hasLedger, oldRecord, err := c.record()
	if err != nil {
		return rep, err
	}

	settings, settingsExists, err := readSettingsMap(c.settingsPath())
	if err != nil {
		return rep, err
	}
	origSettingsBytes, _ := marshalCanonicalJSON(settings)
	if oldRecord {
		env, _ := settings["env"].(map[string]any)
		c.onlyOurValues(env, &ledger)
		if _, set := settings["advisorModel"]; set {
			ledger.AdvisorBackup = nil
		}
	}

	// 1. Restore advisorModel if we removed it
	if settingsExists && ledger.AdvisorBackup != nil && ledger.AdvisorBackup.Existed {
		if cur, _ := settings["advisorModel"].(string); cur != ledger.AdvisorBackup.Value {
			settings["advisorModel"] = ledger.AdvisorBackup.Value
			rep.Changed = true
			rep.Actions = append(rep.Actions, ChangeAction{
				Target:  c.settingsPath(),
				Op:      "update",
				Summary: fmt.Sprintf("restore advisorModel=%q", ledger.AdvisorBackup.Value),
			})
		}
	}

	// 2. Restore/remove managed env keys
	if settingsExists && len(ledger.ManagedEnv) > 0 {
		envMap, _ := settings["env"].(map[string]any)
		if envMap != nil {
			for k, bk := range ledger.ManagedEnv {
				if bk.Existed {
					if cur, _ := envMap[k].(string); cur != bk.Value {
						envMap[k] = bk.Value
						rep.Changed = true
						rep.Actions = append(rep.Actions, ChangeAction{
							Target:  c.settingsPath(),
							Op:      "update",
							Summary: fmt.Sprintf("restore env.%s=%q", k, bk.Value),
						})
					}
				} else if _, had := envMap[k]; had {
					delete(envMap, k)
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{
						Target:  c.settingsPath(),
						Op:      "delete",
						Summary: fmt.Sprintf("remove env.%s", k),
					})
				}
			}
			if len(envMap) == 0 {
				delete(settings, "env")
			} else {
				settings["env"] = envMap
			}
		}
	}

	// 3. Remove our SessionStart hook
	if settingsExists && removeSessionStartHook(settings, ClaudeHookEvent, ClaudeRoutingHookCmd) {
		rep.Changed = true
		rep.Actions = append(rep.Actions, ChangeAction{
			Target:  c.settingsPath(),
			Op:      "delete",
			Summary: fmt.Sprintf("remove %s hook %q", ClaudeHookEvent, ClaudeRoutingHookCmd),
		})
	}

	// 4. Delete only marker-managed agent files
	toDelete := []string{}
	if entries, err := os.ReadDir(c.agentsDir()); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			p := filepath.Join(c.agentsDir(), e.Name())
			if isManagedFile(p) {
				toDelete = append(toDelete, p)
				rep.Changed = true
				rep.Actions = append(rep.Actions, ChangeAction{
					Target:  p,
					Op:      "delete",
					Summary: fmt.Sprintf("delete managed agent %s", e.Name()),
				})
			}
		}
	}

	var newSettingsBytes []byte
	settingsChanged := false
	if settingsExists {
		newSettingsBytes, err = marshalCanonicalJSON(settings)
		if err != nil {
			return rep, err
		}
		settingsChanged = !bytes.Equal(origSettingsBytes, newSettingsBytes)
		if settingsChanged {
			rep.RestartRequired = true
			rep.RestartReason = "settings.json (env / SessionStart hook) changed — exit and restart Claude Code for active sessions to pick up the removal."
		}
	}

	if dryRun {
		return rep, nil
	}

	if settingsChanged {
		if err := writeFileAtomic(c.settingsPath(), newSettingsBytes, 0o644); err != nil {
			return rep, err
		}
	}
	for _, p := range toDelete {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return rep, err
		}
	}
	if hasLedger {
		// A 0.22.0 record stays on disk: another folder may still need it.
		if err := c.keepOldRecord(); err != nil {
			return rep, err
		}
		if !oldRecord {
			_ = os.Remove(c.ledgerPath())
		}
	}
	return rep, nil
}

// Status inspects live Claude Code configuration and detects misconfigurations.
func (c *ClaudeAdapter) Status() (HostStatus, error) {
	info, _ := c.Detect()
	st := HostStatus{
		Host:      "claude",
		Installed: info.Installed,
	}
	settings, exists, err := readSettingsMap(c.settingsPath())
	if err != nil {
		return st, err
	}
	if exists {
		st.MainModel, _ = settings["model"].(string)
		st.MainEffort, _ = settings["effortLevel"].(string)
		st.AdvisorModel, _ = settings["advisorModel"].(string)
		if envMap, ok := settings["env"].(map[string]any); ok {
			st.SubagentModel, _ = envMap["CLAUDE_CODE_SUBAGENT_MODEL"].(string)
			st.SubagentEffort, _ = envMap["CLAUDE_CODE_SUBAGENT_EFFORT"].(string)
			if f, _ := envMap["CLAUDE_CODE_SUBAGENT_MODEL_FORCE"].(string); f == "1" || f == "true" {
				st.ForceModel = true
			}
		}
		st.HookInstalled = hasHook(settings, ClaudeHookEvent, ClaudeRoutingHookCmd)

		if isInvertedAdvisor(st.MainModel, st.AdvisorModel) {
			st.Warnings = append(st.Warnings, fmt.Sprintf(
				"advisorModel=%q is weaker than main model=%q — run with --fix-advisor to remove it",
				st.AdvisorModel, st.MainModel,
			))
		}
		if strings.Contains(strings.ToLower(st.MainModel), "opus") && st.SubagentModel == "" {
			st.Warnings = append(st.Warnings,
				"CLAUDE_CODE_SUBAGENT_MODEL is unset while main model is opus — omitted-model subagents inherit opus!",
			)
		}
	}

	if entries, err := os.ReadDir(c.agentsDir()); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			p := filepath.Join(c.agentsDir(), e.Name())
			name := strings.TrimSuffix(e.Name(), ".md")
			if isManagedFile(p) {
				st.ManagedAgents = append(st.ManagedAgents, name)
			} else {
				st.UserAgents = append(st.UserAgents, name)
			}
		}
	}
	sort.Strings(st.ManagedAgents)
	sort.Strings(st.UserAgents)

	models, _ := c.DiscoverModels()
	st.DiscoveredModels = models
	return st, nil
}

// Audit scans Claude JSONL session/subagent logs over the last N days.
func (c *ClaudeAdapter) Audit(days int) (AuditReport, error) {
	if days <= 0 {
		days = 14
	}
	rep := AuditReport{
		Host:              "claude",
		Days:              days,
		MainModels:        map[string]*ModelUsage{},
		SubagentModels:    map[string]*ModelUsage{},
		AgentCallsByModel: map[string]int{},
		AgentCallsByType:  map[string]int{},
	}

	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	var mainFiles, subFiles []string
	_ = filepath.WalkDir(c.projectsDir(), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		fi, err := d.Info()
		if err != nil || fi.ModTime().Before(cutoff) {
			return nil
		}
		if strings.Contains(filepath.ToSlash(path), "/subagents/") {
			subFiles = append(subFiles, path)
		} else {
			mainFiles = append(mainFiles, path)
		}
		return nil
	})
	rep.MainFiles = len(mainFiles)
	rep.SubagentFiles = len(subFiles)

	scan := func(paths []string, target map[string]*ModelUsage, countAgentCalls bool) {
		for _, p := range paths {
			f, err := os.Open(p)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
			for sc.Scan() {
				line := sc.Bytes()
				if len(line) == 0 {
					continue
				}
				var rec struct {
					Message *struct {
						Model string `json:"model"`
						Usage *struct {
							InputTokens  int64 `json:"input_tokens"`
							OutputTokens int64 `json:"output_tokens"`
							CacheCreate  int64 `json:"cache_creation_input_tokens"`
							CacheRead    int64 `json:"cache_read_input_tokens"`
						} `json:"usage"`
						Content []struct {
							Type  string         `json:"type"`
							Name  string         `json:"name"`
							Input map[string]any `json:"input"`
						} `json:"content"`
					} `json:"message"`
				}
				if json.Unmarshal(line, &rec) != nil || rec.Message == nil {
					continue
				}
				m := rec.Message.Model
				if m != "" && m != "<synthetic>" {
					u := target[m]
					if u == nil {
						u = &ModelUsage{}
						target[m] = u
					}
					u.Turns++
					if rec.Message.Usage != nil {
						u.InputTokens += rec.Message.Usage.InputTokens
						u.OutputTokens += rec.Message.Usage.OutputTokens
						u.CacheWrite += rec.Message.Usage.CacheCreate
						u.CacheRead += rec.Message.Usage.CacheRead
					}
				}
				if countAgentCalls {
					for _, blk := range rec.Message.Content {
						if blk.Type == "tool_use" && (blk.Name == "Agent" || blk.Name == "Task") {
							rep.AgentCallsTotal++
							subType, _ := blk.Input["subagent_type"].(string)
							if subType == "" {
								subType = "default"
							}
							rep.AgentCallsByType[subType]++
							reqModel, _ := blk.Input["model"].(string)
							if reqModel == "" {
								reqModel = "(omitted/inherit)"
							}
							rep.AgentCallsByModel[reqModel]++
						}
					}
				}
			}
			_ = f.Close()
		}
	}

	scan(mainFiles, rep.MainModels, true)
	scan(subFiles, rep.SubagentModels, false)
	return rep, nil
}

// --- helpers ---

func readSettingsMap(path string) (map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]any{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	m := map[string]any{}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, true, fmt.Errorf("parse %s: %w (refusing to touch malformed JSON)", path, err)
	}
	return m, true, nil
}

func marshalCanonicalJSON(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func renderAgentMarkdown(name string, rc RoleConfig) []byte {
	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString("name: " + name + "\n")
	if rc.Description != "" {
		sb.WriteString("description: " + rc.Description + "\n")
	}
	if len(rc.Tools) > 0 {
		sb.WriteString("tools: " + strings.Join(rc.Tools, ", ") + "\n")
	}
	if rc.Model != "" {
		sb.WriteString("model: " + rc.Model + "\n")
	}
	if rc.Effort != "" {
		sb.WriteString("effort: " + rc.Effort + "\n")
	}
	sb.WriteString("---\n")
	sb.WriteString(ManagedMarker + "\n\n")
	sb.WriteString(strings.TrimSpace(rc.Prompt))
	sb.WriteString("\n")
	return []byte(sb.String())
}

func isManagedFile(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), ManagedMarker)
}

func hasHook(settings map[string]any, event, command string) bool {
	hooks, _ := settings["hooks"].(map[string]any)
	entries, _ := hooks[event].([]any)
	for _, e := range entries {
		g, _ := e.(map[string]any)
		inner, _ := g["hooks"].([]any)
		for _, h := range inner {
			hm, _ := h.(map[string]any)
			if c, _ := hm["command"].(string); c == command {
				return true
			}
		}
	}
	return false
}

func upsertSessionStartHook(settings map[string]any, event, matcher, command string, timeout int) bool {
	if hasHook(settings, event, command) {
		return false
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	entries, _ := hooks[event].([]any)
	entry := map[string]any{
		"matcher": matcher,
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": command,
				"timeout": timeout,
			},
		},
	}
	hooks[event] = append(entries, entry)
	settings["hooks"] = hooks
	return true
}

func removeSessionStartHook(settings map[string]any, event, command string) bool {
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		return false
	}
	entries, _ := hooks[event].([]any)
	if len(entries) == 0 {
		return false
	}
	kept := make([]any, 0, len(entries))
	removed := false
	for _, e := range entries {
		g, _ := e.(map[string]any)
		inner, _ := g["hooks"].([]any)
		match := false
		for _, h := range inner {
			hm, _ := h.(map[string]any)
			if c, _ := hm["command"].(string); c == command {
				match = true
				break
			}
		}
		if match {
			removed = true
			continue
		}
		kept = append(kept, e)
	}
	if !removed {
		return false
	}
	if len(kept) == 0 {
		delete(hooks, event)
	} else {
		hooks[event] = kept
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	}
	return true
}

func isInvertedAdvisor(mainModel, advisorModel string) bool {
	if mainModel == "" || advisorModel == "" {
		return false
	}
	rank := func(m string) int {
		l := strings.ToLower(m)
		switch {
		case strings.Contains(l, "opus"):
			return 4
		case strings.Contains(l, "sonnet"):
			return 3
		case strings.Contains(l, "fable"):
			return 2
		case strings.Contains(l, "haiku"):
			return 1
		default:
			return 0
		}
	}
	rm, ra := rank(mainModel), rank(advisorModel)
	return rm > 0 && ra > 0 && ra < rm
}

func collectRecentJSONL(root string, window time.Duration, limit int) []string {
	type fileTime struct {
		path string
		mt   time.Time
	}
	cutoff := time.Now().Add(-window)
	var list []fileTime
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		fi, err := d.Info()
		if err != nil || fi.ModTime().Before(cutoff) {
			return nil
		}
		list = append(list, fileTime{path: path, mt: fi.ModTime()})
		return nil
	})
	sort.Slice(list, func(i, j int) bool { return list[i].mt.After(list[j].mt) })
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = x.path
	}
	return out
}

func extractModelsFromJSONL(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	lines := 0
	for sc.Scan() && lines < 300 {
		lines++
		var rec struct {
			Message *struct {
				Model string `json:"model"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) == nil && rec.Message != nil {
			m := rec.Message.Model
			if strings.HasPrefix(m, "claude-") {
				seen[m] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	return out
}
