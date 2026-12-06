package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	delegatehost "ctx-optimize-delegate-hosts-spike"
)

func main() {
	claude, err := delegatehost.NewClaudeAdapter()
	if err != nil {
		fatal(err)
	}
	reg := delegatehost.NewRegistry(claude)

	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" {
		printUsage(reg)
		return
	}
	if os.Args[1] == "hosts" {
		for _, name := range reg.Names() {
			a, _ := reg.Get(name)
			info, _ := a.Detect()
			fmt.Printf("%-10s installed=%v config=%s\n", name, info.Installed, info.ConfigPath)
		}
		return
	}

	hostName := os.Args[1]
	adapter, err := reg.Get(hostName)
	if err != nil {
		fatal(err)
	}
	if len(os.Args) < 3 {
		printUsage(reg)
		os.Exit(1)
	}
	action := os.Args[2]
	args := os.Args[3:]

	switch action {
	case "models":
		models, err := adapter.DiscoverModels()
		if err != nil {
			fatal(err)
		}
		printJSONOrTable(args, models, func() {
			fmt.Printf("Discovered models for %s (aliases auto-track future versions):\n", hostName)
			for _, m := range models {
				tag := ""
				if m.Recommended {
					tag = " [recommended]"
				}
				if m.ResolvesTo != "" {
					fmt.Printf("  %-22s (%-5s) -> %s%s\n", m.ID, m.Kind, m.ResolvesTo, tag)
				} else {
					fmt.Printf("  %-22s (%-5s, from %s)%s\n", m.ID, m.Kind, m.Source, tag)
				}
			}
		})
	case "status":
		st, err := adapter.Status()
		if err != nil {
			fatal(err)
		}
		printJSONOrTable(args, st, func() {
			fmt.Printf("Host:            %s (installed=%v)\n", st.Host, st.Installed)
			fmt.Printf("Main model:      %s (effort=%s)\n", st.MainModel, st.MainEffort)
			if st.AdvisorModel != "" {
				fmt.Printf("Advisor model:   %s\n", st.AdvisorModel)
			}
			fmt.Printf("Subagent model:  %s (effort=%s, force=%v)\n", emptyOr(st.SubagentModel, "(unset -> inherits main)"), emptyOr(st.SubagentEffort, "(unset)"), st.ForceModel)
			fmt.Printf("Routing hook:    %v\n", st.HookInstalled)
			fmt.Printf("Managed agents:  %v\n", st.ManagedAgents)
			fmt.Printf("User agents:     %v\n", st.UserAgents)
			for _, w := range st.Warnings {
				fmt.Printf("WARNING: %s\n", w)
			}
		})
	case "audit":
		fs := flag.NewFlagSet("audit", flag.ExitOnError)
		days := fs.Int("days", 14, "lookback window in days")
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(args)
		rep, err := adapter.Audit(*days)
		if err != nil {
			fatal(err)
		}
		if *asJSON {
			enc, _ := json.MarshalIndent(rep, "", "  ")
			fmt.Println(string(enc))
			return
		}
		fmt.Printf("Audit (%s, last %d days): %d main sessions, %d subagent files\n", rep.Host, rep.Days, rep.MainFiles, rep.SubagentFiles)
		fmt.Println("Main models:")
		printUsageMap(rep.MainModels)
		fmt.Println("Subagent models:")
		printUsageMap(rep.SubagentModels)
		fmt.Printf("Agent tool calls (%d total) by requested model:\n", rep.AgentCallsTotal)
		keys := sortedKeys(rep.AgentCallsByModel)
		for _, k := range keys {
			fmt.Printf("  %-22s %d\n", k, rep.AgentCallsByModel[k])
		}
	case "on":
		fs := flag.NewFlagSet("on", flag.ExitOnError)
		dryRun := fs.Bool("dry-run", false, "preview changes without writing")
		subModel := fs.String("subagent-model", "", "override default subagent model")
		subEffort := fs.String("subagent-effort", "", "override default subagent effort")
		forceModel := fs.Bool("force-model", false, "set CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1")
		cfgFile := fs.String("config", "", "JSON HostConfig file")
		_ = fs.Parse(args)

		cfg := adapter.DefaultConfig()
		if *cfgFile != "" {
			b, err := os.ReadFile(*cfgFile)
			if err != nil {
				fatal(err)
			}
			if err := json.Unmarshal(b, &cfg); err != nil {
				fatal(err)
			}
		}
		if *subModel != "" {
			cfg.SubagentModel = *subModel
		}
		if *subEffort != "" {
			cfg.SubagentEffort = *subEffort
		}
		if *forceModel {
			cfg.ForceModel = true
		}
		rep, err := adapter.Apply(cfg, *dryRun)
		if err != nil {
			fatal(err)
		}
		printReport(rep)
	case "off":
		fs := flag.NewFlagSet("off", flag.ExitOnError)
		dryRun := fs.Bool("dry-run", false, "preview uninstall without writing")
		_ = fs.Parse(args)
		rep, err := adapter.Remove(*dryRun)
		if err != nil {
			fatal(err)
		}
		printReport(rep)
	case "setup":
		runInteractiveSetup(adapter)
	default:
		printUsage(reg)
		os.Exit(1)
	}
}

func runInteractiveSetup(adapter delegatehost.HostAdapter) {
	models, _ := adapter.DiscoverModels()
	cfg := adapter.DefaultConfig()
	in := bufio.NewReader(os.Stdin)

	fmt.Printf("=== ctx-optimize delegate %s setup ===\n", adapter.Name())
	fmt.Println("Available models (aliases auto-upgrade across versions; or type any custom ID):")
	for i, m := range models {
		extra := ""
		if m.ResolvesTo != "" {
			extra = " -> " + m.ResolvesTo
		}
		fmt.Printf("  [%d] %-20s (%s%s)\n", i+1, m.ID, m.Kind, extra)
	}
	pick := func(prompt, def string) string {
		fmt.Printf("%s [%s]: ", prompt, def)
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

	preview, err := adapter.Apply(cfg, true)
	if err != nil {
		fatal(err)
	}
	printReport(preview)
	fmt.Print("Apply these changes? [y/N]: ")
	ans, _ := in.ReadString('\n')
	if strings.ToLower(strings.TrimSpace(ans)) != "y" {
		fmt.Println("Aborted (no files changed).")
		return
	}
	res, err := adapter.Apply(cfg, false)
	if err != nil {
		fatal(err)
	}
	printReport(res)
}

func printUsage(reg *delegatehost.Registry) {
	fmt.Printf("Usage: delegate-hosts <host|hosts> <models|setup|on|off|status|audit> [flags]\n")
	fmt.Printf("Registered hosts: %v\n", reg.Names())
}

func printJSONOrTable(args []string, v any, tableFn func()) {
	for _, a := range args {
		if a == "--json" {
			b, _ := json.MarshalIndent(v, "", "  ")
			fmt.Println(string(b))
			return
		}
	}
	tableFn()
}

func printReport(rep delegatehost.ChangeReport) {
	mode := "APPLIED"
	if rep.DryRun {
		mode = "DRY-RUN"
	}
	fmt.Printf("[%s] host=%s changed=%v restart_required=%v (%d actions)\n", mode, rep.Host, rep.Changed, rep.RestartRequired, len(rep.Actions))
	for _, a := range rep.Actions {
		fmt.Printf("  %-6s %s — %s\n", a.Op, a.Target, a.Summary)
	}
	if rep.RestartRequired {
		fmt.Printf("WARNING (restart): %s\n", rep.RestartReason)
	} else if rep.Changed {
		fmt.Println("OK (no restart needed): ~/.claude/agents/ hot-reloads automatically within seconds.")
	}
}

func printUsageMap(m map[string]*delegatehost.ModelUsage) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		u := m[k]
		fmt.Printf("  %-22s turns=%-6d out=%-10d cache_r=%d\n", k, u.Turns, u.OutputTokens, u.CacheRead)
	}
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func emptyOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}
