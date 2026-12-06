package delegatehost

import (
	"bufio"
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

// CopilotAdapter manages host-native subagent routing for the GitHub Copilot CLI
// (ADR 2026-12-06-copilot-host, on the ADR 2026-12-05 pattern): managed
// ctx-*.agent.md custom agents in $COPILOT_HOME/agents (default ~/.copilot/agents)
// with a `model:` line when the user chooses one and a `tools:` list that keeps
// read-only roles read-only.
//
// What differs from Claude, by design and verified on Copilot CLI 1.0.117 and the
// custom-agents reference: model ids are whatever the user's Copilot (or BYOK
// provider) offers, so NOTHING is hard-coded and a role with no model inherits
// the lead's; there is no effort field; there is no routing hook (the lead agent
// picks a custom agent through its own agent tool); and a session's usage is plain
// JSONL (session-state/<id>/events.jsonl), so audit is real.
type CopilotAdapter struct {
	Home          string // default: $COPILOT_HOME, else ~/.copilot
	StateDir      string // default: $CTX_OPTIMIZE_STATE_DIR or ~/ctxoptimize
	SkipCLIDiscov bool   // true in unit tests to avoid shelling out to `copilot help config`
}

func NewCopilotAdapter() (*CopilotAdapter, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	h := os.Getenv("COPILOT_HOME")
	if h == "" {
		h = filepath.Join(home, ".copilot")
	}
	stateDir := os.Getenv("CTX_OPTIMIZE_STATE_DIR")
	if stateDir == "" {
		stateDir = filepath.Join(home, "ctxoptimize")
	}
	return &CopilotAdapter{Home: h, StateDir: stateDir}, nil
}

func (c *CopilotAdapter) Name() string { return "copilot" }

func (c *CopilotAdapter) Capabilities() HostCaps {
	return HostCaps{SubagentFiles: true, SubagentEnv: false, Hooks: false, Skills: true, FamilyModels: false, AuditLogs: true}
}

func (c *CopilotAdapter) agentsDir() string    { return filepath.Join(c.Home, "agents") }
func (c *CopilotAdapter) settingsPath() string { return filepath.Join(c.Home, "settings.json") }
func (c *CopilotAdapter) sessionsDir() string  { return filepath.Join(c.Home, "session-state") }
func (c *CopilotAdapter) ledgerPath() string {
	return filepath.Join(c.StateDir, "delegate-host-copilot.json")
}

func (c *CopilotAdapter) Detect() (HostInfo, error) {
	_, err := os.Stat(c.Home)
	_, lerr := exec.LookPath("copilot")
	return HostInfo{Name: "copilot", Installed: err == nil || lerr == nil, ConfigPath: c.settingsPath(), AgentsDir: c.agentsDir()}, nil
}

// DefaultConfig reuses the four role prompts of the Claude adapter (the roles are
// the product, not the host) but leaves every model empty: Copilot model ids
// depend on the account, org policy and BYOK provider and cannot be guessed.
func (c *CopilotAdapter) DefaultConfig() HostConfig {
	base := (&ClaudeAdapter{}).DefaultConfig()
	roles := map[string]RoleConfig{}
	for name, rc := range base.Roles {
		rc.Model, rc.Effort = "", ""
		roles[name] = rc
	}
	return HostConfig{
		Enabled:               true,
		InstallAgents:         true,
		PreferredFamilyModels: map[string]string{},
		Roles:                 roles,
	}
}

// DiscoverModels lists, without hard-coding any version: the model named in
// settings.json, the models in agent files, the user's saved custom models, and the
// ids `copilot help config` prints for its `model` setting (5 s cap).
func (c *CopilotAdapter) DiscoverModels() ([]ModelOption, error) {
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
	if m, exists, err := readSettingsMap(c.settingsPath()); err == nil && exists {
		if s, _ := m["model"].(string); s != "" {
			add(s, "settings")
		}
	}
	if ents, err := os.ReadDir(c.agentsDir()); err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".agent.md") {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(c.agentsDir(), e.Name())); err == nil {
				add(copilotFrontmatter(string(b), "model"), "agents")
			}
		}
	}
	if saved, ok, err := LoadSavedHostConfig(c.StateDir, "copilot"); err == nil && ok {
		for _, cm := range saved.CustomModels {
			add(cm.ID, "custom")
		}
	}
	if !c.SkipCLIDiscov {
		if bin, err := exec.LookPath("copilot"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "help", "config")
			cmd.Env = append(os.Environ(), "COPILOT_HOME="+c.Home, "COPILOT_AUTO_UPDATE=false")
			if out, err := cmd.Output(); err == nil {
				for _, id := range modelIDsFromHelp(string(out)) {
					add(id, "cli")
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

// modelIDsFromHelp reads the `model` section of `copilot help config`: the lines that are
// exactly a quoted id ("claude-sonnet-5.5") under the "model:" heading.
func modelIDsFromHelp(help string) []string {
	var ids []string
	in := false
	sc := bufio.NewScanner(strings.NewReader(help))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "`model`:"):
			in = true
		case in && strings.HasPrefix(line, "- \"") && strings.HasSuffix(line, "\""):
			if id := strings.Trim(strings.TrimPrefix(line, "- "), "\""); id != "" && !strings.ContainsAny(id, " \t") {
				ids = append(ids, id)
			}
		case in && line == "":
			if len(ids) > 0 {
				return ids
			}
		case in && strings.HasPrefix(line, "`"):
			return ids // the next setting started
		}
	}
	return ids
}

// modelFor is the model written into a role: ForceModel overrides every role with the
// default; otherwise the role's own choice, then the default, then none (inherit).
func (c *CopilotAdapter) modelFor(cfg HostConfig, rc RoleConfig) string {
	if cfg.ForceModel && cfg.SubagentModel != "" {
		return cfg.SubagentModel
	}
	if rc.Model != "" {
		return rc.Model
	}
	return cfg.SubagentModel
}

// copilotTools maps a role's tool names (Claude spelling) to Copilot's tool aliases
// (read, search, execute, edit, web, agent). A read-only role with no list gets read
// and search only; anything unmapped is dropped (Copilot ignores unknown names anyway).
func copilotTools(rc RoleConfig) []string {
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
			add("execute")
		case "read":
			add("read")
		case "grep", "glob", "search":
			add("search")
		case "edit", "write", "multiedit", "notebookedit":
			add("edit")
		case "webfetch", "websearch", "web":
			add("web")
		case "task", "agent":
			add("agent")
		}
	}
	if len(out) == 0 && rc.ReadOnly {
		return []string{"read", "search"}
	}
	return out
}

// renderCopilotAgent writes one custom agent file.
func renderCopilotAgent(name string, rc RoleConfig, model string) []byte {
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
	if tools := copilotTools(rc); len(tools) > 0 {
		q := make([]string, len(tools))
		for i, t := range tools {
			q[i] = copilotQuoteYAML(t)
		}
		sb.WriteString("tools: [" + strings.Join(q, ", ") + "]\n")
	}
	sb.WriteString("---\n")
	sb.WriteString(ManagedMarker + "\n\n")
	sb.WriteString(strings.TrimSpace(rc.Prompt))
	sb.WriteString("\n")
	return []byte(sb.String())
}

func copilotQuoteYAML(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s) + "\""
}

func (c *CopilotAdapter) agentPath(name string) string {
	return filepath.Join(c.agentsDir(), name+".agent.md")
}

func (c *CopilotAdapter) Apply(cfg HostConfig, dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "copilot", DryRun: dryRun}
	ledger, _, err := loadLedger(c.ledgerPath())
	if err != nil {
		return rep, err
	}
	ledger.Host = "copilot"

	roleNames := make([]string, 0, len(cfg.Roles))
	for name := range cfg.Roles {
		roleNames = append(roleNames, name)
	}
	sort.Strings(roleNames)

	plannedWrites := map[string][]byte{}
	var plannedDeletes, next []string
	if cfg.InstallAgents {
		for _, name := range roleNames {
			rc := cfg.Roles[name]
			path := c.agentPath(name)
			if !rc.Enabled {
				if isManagedFile(path) {
					plannedDeletes = append(plannedDeletes, path)
					rep.Changed = true
					rep.Actions = append(rep.Actions, ChangeAction{Target: path, Op: "delete", Summary: "remove disabled managed agent " + name})
				}
				continue
			}
			model := c.modelFor(cfg, rc)
			want := renderCopilotAgent(name, rc, model)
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
			p := c.agentPath(old)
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
		rep.RestartReason = "Copilot CLI loads custom agents when a session starts; restart running copilot sessions (or /restart) to pick this up."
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
	return rep, saveLedger(c.ledgerPath(), ledger)
}

func (c *CopilotAdapter) Remove(dryRun bool) (ChangeReport, error) {
	rep := ChangeReport{Host: "copilot", DryRun: dryRun}
	ledger, has, err := loadLedger(c.ledgerPath())
	if err != nil {
		return rep, err
	}
	for _, name := range ledger.ManagedAgents {
		p := c.agentPath(name)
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
		rep.RestartReason = "restart running copilot sessions so the removed agents leave their list."
	}
	if has && !dryRun {
		if err := os.Remove(c.ledgerPath()); err != nil && !os.IsNotExist(err) {
			return rep, err
		}
	}
	return rep, nil
}

func (c *CopilotAdapter) Status() (HostStatus, error) {
	info, _ := c.Detect()
	st := HostStatus{Host: "copilot", Installed: info.Installed, ManagedAgents: []string{}, UserAgents: []string{}, Extra: map[string]string{}}
	if m, exists, err := readSettingsMap(c.settingsPath()); err == nil && exists {
		st.MainModel, _ = m["model"].(string)
	}
	models := map[string]int{}
	if ents, err := os.ReadDir(c.agentsDir()); err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".agent.md") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".agent.md")
			p := filepath.Join(c.agentsDir(), e.Name())
			if isManagedFile(p) {
				st.ManagedAgents = append(st.ManagedAgents, name)
				if b, err := os.ReadFile(p); err == nil {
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
	if saved, ok, err := LoadSavedHostConfig(c.StateDir, "copilot"); err == nil && ok {
		st.ForceModel = saved.ForceModel
	}
	return st, nil
}

// Audit sums the per-model usage Copilot records when a session ends: the
// session.shutdown event of every <home>/session-state/<id>/events.jsonl touched
// in the last days. modelMetrics is the whole session; agentMetrics splits it per
// agent ("main" for the lead, any other key for a sub-agent).
func (c *CopilotAdapter) Audit(days int) (AuditReport, error) {
	rep := AuditReport{Host: "copilot", Days: days, MainModels: map[string]*ModelUsage{}, SubagentModels: map[string]*ModelUsage{},
		AgentCallsByModel: map[string]int{}, AgentCallsByType: map[string]int{}}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	dirs, err := os.ReadDir(c.sessionsDir())
	if err != nil {
		return rep, nil // no sessions yet: an empty report, not an error
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		p := filepath.Join(c.sessionsDir(), d.Name(), "events.jsonl")
		st, err := os.Stat(p)
		if err != nil || st.ModTime().Before(cutoff) {
			continue
		}
		c.auditSession(p, &rep)
	}
	return rep, nil
}

type copilotMetricUsage struct {
	Requests struct {
		Count int `json:"count"`
	} `json:"requests"`
	Usage struct {
		In         int64 `json:"inputTokens"`
		Out        int64 `json:"outputTokens"`
		CacheRead  int64 `json:"cacheReadTokens"`
		CacheWrite int64 `json:"cacheWriteTokens"`
	} `json:"usage"`
}

func (m copilotMetricUsage) add(dst map[string]*ModelUsage, model string) {
	u := dst[model]
	if u == nil {
		u = &ModelUsage{}
		dst[model] = u
	}
	u.Turns += m.Requests.Count
	u.InputTokens += m.Usage.In
	u.OutputTokens += m.Usage.Out
	u.CacheRead += m.Usage.CacheRead
	u.CacheWrite += m.Usage.CacheWrite
}

func (c *CopilotAdapter) auditSession(path string, rep *AuditReport) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var shutdown struct {
		Type string `json:"type"`
		Data struct {
			AgentMetrics map[string]struct {
				ModelMetrics map[string]copilotMetricUsage `json:"modelMetrics"`
			} `json:"agentMetrics"`
		} `json:"data"`
	}
	found := false
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"session.shutdown"`)) {
			continue
		}
		var ev struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Type != "session.shutdown" {
			continue
		}
		shutdown.Data.AgentMetrics = nil
		if json.Unmarshal(ev.Data, &shutdown.Data) == nil {
			found = true
		}
	}
	if !found {
		return
	}
	hasMain, hasSub := false, false
	for agent, am := range shutdown.Data.AgentMetrics {
		for model, mm := range am.ModelMetrics {
			if agent == "main" {
				mm.add(rep.MainModels, model)
				hasMain = true
				continue
			}
			mm.add(rep.SubagentModels, model)
			rep.AgentCallsTotal += mm.Requests.Count
			rep.AgentCallsByModel[model] += mm.Requests.Count
			rep.AgentCallsByType[agent] += mm.Requests.Count
			hasSub = true
		}
	}
	if hasMain {
		rep.MainFiles++
	}
	if hasSub {
		rep.SubagentFiles++
	}
}

// copilotFrontmatter reads one top-level scalar from a markdown file's YAML frontmatter.
func copilotFrontmatter(doc, key string) string {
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
