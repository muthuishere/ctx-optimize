package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/delegatehost"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

const delegateHostUsage = "usage: ctx-optimize delegate <hosts | claude|devin|opencode|copilot|agy <models|setup|on|off|status|audit>> [flags]"

func cmdDelegateHost(args []string, stdout, stderr io.Writer) error {
	reg, err := delegatehost.DefaultRegistry()
	if err != nil {
		return err
	}
	f := parseFlags(args)
	if len(f.args) == 0 {
		return fmt.Errorf("%s", delegateHostUsage)
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}

	if f.args[0] == "hosts" {
		type hostRow struct {
			delegatehost.HostInfo
			Caps delegatehost.HostCaps `json:"capabilities"`
		}
		var rows []hostRow
		for _, name := range reg.Names() {
			a, _ := reg.Get(name)
			info, _ := a.Detect()
			rows = append(rows, hostRow{HostInfo: info, Caps: a.Capabilities()})
		}
		if f.bools["json"] {
			return writeHostJSON(stdout, rows)
		}
		for _, r := range rows {
			fmt.Fprintf(stdout, "%-10s installed=%-5v config=%s\n", r.Name, r.Installed, r.ConfigPath)
		}
		return nil
	}

	hostName := f.args[0]
	adapter, err := reg.Get(hostName)
	if err != nil {
		return err
	}
	if len(f.args) < 2 {
		return fmt.Errorf("%s", delegateHostUsage)
	}
	action := f.args[1]

	switch action {
	case "models":
		models, err := adapter.DiscoverModels()
		if err != nil {
			return err
		}
		if f.bools["json"] {
			return writeHostJSON(stdout, models)
		}
		fmt.Fprintf(stdout, "Discovered models for %s (aliases auto-track future versions):\n", hostName)
		for _, m := range models {
			tag := ""
			if m.Recommended {
				tag = " [recommended]"
			}
			if m.ResolvesTo != "" {
				fmt.Fprintf(stdout, "  %-22s (%-5s) -> %s%s\n", m.ID, m.Kind, m.ResolvesTo, tag)
			} else {
				fmt.Fprintf(stdout, "  %-22s (%-5s, from %s)%s\n", m.ID, m.Kind, m.Source, tag)
			}
		}
		return nil

	case "status":
		st, err := adapter.Status()
		if err != nil {
			return err
		}
		if f.bools["json"] {
			return writeHostJSON(stdout, st)
		}
		fmt.Fprintf(stdout, "Host:            %s (installed=%v)\n", st.Host, st.Installed)
		fmt.Fprintf(stdout, "Main model:      %s (effort=%s)\n", emptyFallback(st.MainModel, "(unset)"), emptyFallback(st.MainEffort, "(unset)"))
		if st.AdvisorModel != "" {
			fmt.Fprintf(stdout, "Advisor model:   %s\n", st.AdvisorModel)
		}
		model := emptyFallback(st.SubagentModel, "(unset -> inherits main)")
		if st.SubagentModelSource != "" {
			model += " (from " + st.SubagentModelSource + ")"
		}
		fmt.Fprintf(stdout, "Subagent model:  %s (effort=%s, force=%v)\n", model, emptyFallback(st.SubagentEffort, "(unset)"), st.ForceModel)
		fmt.Fprintf(stdout, "Routing hook:    %v\n", st.HookInstalled)
		fmt.Fprintf(stdout, "Managed agents:  %v\n", st.ManagedAgents)
		fmt.Fprintf(stdout, "User agents:     %v\n", st.UserAgents)
		for _, w := range st.Warnings {
			fmt.Fprintf(stdout, "WARNING: %s\n", w)
		}
		return nil

	case "audit":
		days := 14
		if s := f.strs["days"]; s != "" {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				days = n
			}
		}
		rep, err := adapter.Audit(days)
		if err != nil {
			return err
		}
		if f.bools["json"] {
			return writeHostJSON(stdout, rep)
		}
		fmt.Fprintf(stdout, "Audit (%s, last %d days): %d main sessions, %d subagent files\n", rep.Host, rep.Days, rep.MainFiles, rep.SubagentFiles)
		fmt.Fprintln(stdout, "Main models:")
		printHostUsageMap(stdout, rep.MainModels)
		fmt.Fprintln(stdout, "Subagent models:")
		printHostUsageMap(stdout, rep.SubagentModels)
		fmt.Fprintf(stdout, "Agent tool calls (%d total) by requested model:\n", rep.AgentCallsTotal)
		keys := make([]string, 0, len(rep.AgentCallsByModel))
		for k := range rep.AgentCallsByModel {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(stdout, "  %-22s %d\n", k, rep.AgentCallsByModel[k])
		}
		return nil

	case "on":
		cfg := loadHostConfig(adapter, root)
		if cfgPath := f.strs["config"]; cfgPath != "" {
			b, err := os.ReadFile(cfgPath)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(b, &cfg); err != nil {
				return err
			}
		}
		if s := f.strs["subagent-model"]; s != "" {
			cfg.SubagentModel = s
		}
		if s := f.strs["subagent-effort"]; s != "" {
			cfg.SubagentEffort = s
		}
		if f.bools["force-model"] {
			cfg.ForceModel = true
		}
		if f.bools["fix-advisor"] {
			cfg.FixInvertedAdvisor = true
		}
		rep, err := applyHostConfig(adapter, root, cfg, f.bools["dry-run"])
		if err != nil {
			return err
		}
		if f.bools["json"] {
			return writeHostJSON(stdout, rep)
		}
		printHostChangeReport(stdout, rep)
		return nil

	case "off":
		dryRun := f.bools["dry-run"]
		rep, err := adapter.Remove(dryRun)
		if err != nil {
			return err
		}
		if f.bools["json"] {
			return writeHostJSON(stdout, rep)
		}
		printHostChangeReport(stdout, rep)
		return nil

	case "setup":
		return runInteractiveHostSetup(adapter, root, stdout, os.Stdin)

	default:
		return fmt.Errorf("unknown delegate %s action %q (%s)", hostName, action, delegateHostUsage)
	}
}

// loadHostConfig and applyHostConfig are the one way helpers are switched on,
// for "delegate <host> on" and "config output-delegate on".
func loadHostConfig(adapter delegatehost.HostAdapter, stateDir string) delegatehost.HostConfig {
	if saved, ok, err := delegatehost.LoadSavedHostConfig(stateDir, adapter.Name()); err == nil && ok {
		return saved
	}
	return adapter.DefaultConfig()
}

func applyHostConfig(adapter delegatehost.HostAdapter, stateDir string, cfg delegatehost.HostConfig, dryRun bool) (delegatehost.ChangeReport, error) {
	rep, err := adapter.Apply(cfg, dryRun)
	if err == nil && !dryRun {
		_ = delegatehost.SaveHostConfig(stateDir, adapter.Name(), cfg)
	}
	return rep, err
}

func runInteractiveHostSetup(adapter delegatehost.HostAdapter, stateDir string, stdout io.Writer, stdin io.Reader) error {
	models, _ := adapter.DiscoverModels()
	cfg := loadHostConfig(adapter, stateDir)
	in := bufio.NewReader(stdin)

	fmt.Fprintf(stdout, "=== ctx-optimize delegate %s setup ===\n", adapter.Name())
	fmt.Fprintln(stdout, "Available models (aliases auto-upgrade across versions; or type any custom ID):")
	for i, m := range models {
		extra := ""
		if m.ResolvesTo != "" {
			extra = " -> " + m.ResolvesTo
		}
		tag := ""
		if m.Recommended {
			tag = " [recommended]"
		}
		fmt.Fprintf(stdout, "  [%d] %-20s (%s%s)%s\n", i+1, m.ID, m.Kind, extra, tag)
	}
	pick := func(prompt, def string) string {
		fmt.Fprintf(stdout, "%s [%s]: ", prompt, def)
		line, _ := in.ReadString('\n')
		line = strings.TrimSpace(line)
		if line == "" {
			return def
		}
		if idx, err := strconv.Atoi(line); err == nil && idx >= 1 && idx <= len(models) {
			return models[idx-1].ID
		}
		return line
	}

	cfg.SubagentModel = pick("Default subagent model (number, alias, or custom ID)", cfg.SubagentModel)
	cfg.SubagentEffort = pick("Default subagent effort (low/medium/high)", cfg.SubagentEffort)

	roleNames := make([]string, 0, len(cfg.Roles))
	for k := range cfg.Roles {
		roleNames = append(roleNames, k)
	}
	sort.Strings(roleNames)
	for _, r := range roleNames {
		rc := cfg.Roles[r]
		rc.Model = pick(fmt.Sprintf("Role %s model", r), rc.Model)
		rc.Effort = pick(fmt.Sprintf("Role %s effort", r), rc.Effort)
		cfg.Roles[r] = rc
	}

	if st, err := adapter.Status(); err == nil && len(st.Warnings) > 0 {
		for _, w := range st.Warnings {
			if strings.Contains(w, "advisorModel=") {
				fmt.Fprintf(stdout, "Detected warning: %s\nRemove inverted advisorModel (restorable on off)? [y/N]: ", w)
				ans, _ := in.ReadString('\n')
				if strings.ToLower(strings.TrimSpace(ans)) == "y" {
					cfg.FixInvertedAdvisor = true
				}
			}
		}
	}

	preview, err := adapter.Apply(cfg, true)
	if err != nil {
		return err
	}
	printHostChangeReport(stdout, preview)
	fmt.Fprint(stdout, "Apply and save these changes? [y/N]: ")
	ans, _ := in.ReadString('\n')
	if strings.ToLower(strings.TrimSpace(ans)) != "y" {
		fmt.Fprintln(stdout, "Aborted (no files changed).")
		return nil
	}
	res, err := adapter.Apply(cfg, false)
	if err != nil {
		return err
	}
	_ = delegatehost.SaveHostConfig(stateDir, adapter.Name(), cfg)
	printHostChangeReport(stdout, res)
	return nil
}

func printHostChangeReport(w io.Writer, rep delegatehost.ChangeReport) {
	mode := "APPLIED"
	if rep.DryRun {
		mode = "DRY-RUN"
	}
	fmt.Fprintf(w, "[%s] host=%s changed=%v restart_required=%v (%d actions)\n", mode, rep.Host, rep.Changed, rep.RestartRequired, len(rep.Actions))
	for _, a := range rep.Actions {
		fmt.Fprintf(w, "  %-6s %s — %s\n", a.Op, a.Target, a.Summary)
	}
	if rep.RestartRequired {
		fmt.Fprintf(w, "WARNING (restart): %s\n", rep.RestartReason)
	} else if rep.Changed {
		fmt.Fprintln(w, "OK (no restart needed): ~/.claude/agents/ hot-reloads automatically within seconds.")
	}
}

func printHostUsageMap(w io.Writer, m map[string]*delegatehost.ModelUsage) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		u := m[k]
		fmt.Fprintf(w, "  %-22s turns=%-6d out=%-10d cache_r=%d\n", k, u.Turns, u.OutputTokens, u.CacheRead)
	}
}

func emptyFallback(s, fb string) string {
	if s == "" {
		return fb
	}
	return s
}

func writeHostJSON(w io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func hookRoutingPointer(stdout io.Writer) {
	out := map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     delegatehost.ClaudeHookEvent,
			"additionalContext": delegatehost.FixedRoutingPointer,
		},
	}
	b, err := json.Marshal(out)
	if err != nil {
		return
	}
	_, _ = stdout.Write(append(b, '\n'))
}
