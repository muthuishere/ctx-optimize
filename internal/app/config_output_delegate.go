package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/delegatehost"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// `config output-delegate` switches the helper agents on or off for one, several
// or all agents (ADR 2026-12-23-config-output-delegate). It runs the same code as
// `delegate <host> on|off`. Not the output_delegation switch (external-worker).

const outputDelegateWord = "output-delegate"

const outputDelegateUsage = "usage: ctx-optimize config output-delegate [on|off] [--claude --devin --opencode --copilot --agy --all] [--dry-run] [--json]"

var outputDelegateHosts = []string{"claude", "devin", "opencode", "copilot", "agy"}

// outputDelegateFlags are this verb's own flags; other config keys refuse them.
var outputDelegateFlags = append([]string{"all", "codex", "dry-run"}, outputDelegateHosts...)

type helperRow struct {
	Host            string                      `json:"host"`
	Result          string                      `json:"result"`
	Actions         []delegatehost.ChangeAction `json:"actions,omitempty"`
	RestartRequired bool                        `json:"restart_required"`
	RestartReason   string                      `json:"restart_reason,omitempty"`
}

// refuseHelperFlags keeps the flags of output-delegate from being silently
// ignored on another config key ("config hooks NONE --dry-run" would write).
func refuseHelperFlags(f *flags) error {
	for _, name := range outputDelegateFlags {
		if _, ok := f.strs[name]; ok || f.bools[name] {
			return fmt.Errorf("--%s belongs to: ctx-optimize config output-delegate", name)
		}
	}
	return nil
}

func configOutputDelegate(f *flags, storeRoot string, stdout io.Writer) error {
	words := append([]string(nil), f.args[1:]...)
	// The flag parser reads "--claude on" as claude=on: give the word back.
	for _, name := range append([]string{"json", "project", "global"}, outputDelegateFlags...) {
		if v, ok := f.strs[name]; ok {
			f.bools[name] = true
			words = append(words, v)
		}
	}
	if f.bools["project"] {
		return fmt.Errorf("helper agents are machine-wide: --project is not supported (a repo must not choose which model runs)")
	}
	if f.bools["codex"] {
		return fmt.Errorf("helper agents are not supported on Codex")
	}
	if len(words) > 1 {
		return fmt.Errorf("%s", outputDelegateUsage)
	}
	action := ""
	if len(words) == 1 {
		v, err := switches.Normalize(words[0])
		if err != nil {
			return fmt.Errorf("%w\n%s", err, outputDelegateUsage)
		}
		action = v
	}
	reg, err := delegatehost.DefaultRegistry()
	if err != nil {
		return err
	}
	if action == "" {
		return outputDelegateStatus(reg, f.bools["json"], stdout)
	}

	named := map[string]bool{}
	for _, h := range outputDelegateHosts {
		named[h] = f.bools[h]
	}
	all := f.bools["all"]
	if !all {
		all = true
		for _, h := range outputDelegateHosts {
			all = all && !named[h]
		}
	}
	dryRun := f.bools["dry-run"]
	var rows []helperRow
	failed, present := 0, 0
	for _, name := range outputDelegateHosts {
		if !all && !named[name] {
			continue
		}
		adapter, err := reg.Get(name)
		if err != nil {
			return err
		}
		row := helperRow{Host: name}
		// "off" also undoes a host whose program has since been removed.
		if !delegatehost.Installed(adapter) && !(action == "off" && delegatehost.HasRecord(adapter)) {
			row.Result = "not installed"
			if named[name] {
				row.Result = "failed: not installed on this machine, nothing written"
				failed++
			}
			rows = append(rows, row)
			continue
		}
		present++
		rep, changed, err := switchHelpers(adapter, storeRoot, action == "on", dryRun, f.keepAdvisor)
		row.Actions, row.RestartRequired, row.RestartReason = rep.Actions, rep.RestartRequired, rep.RestartReason
		switch {
		case err != nil:
			row.Result = "failed: " + err.Error()
			failed++
		case !changed:
			row.Result = "already " + action
			row.RestartRequired, row.RestartReason = false, ""
		case dryRun:
			row.Result = "would change"
		default:
			row.Result = "changed"
			// Claude reloads agent files by itself; the others read them at session start.
			if !row.RestartRequired && name != "claude" {
				row.RestartRequired, row.RestartReason = true, "start a new "+name+" session to pick this up."
			}
			audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.output-delegate " + action, Target: name})
		}
		rows = append(rows, row)
	}

	if f.bools["json"] {
		if err := writeHostJSON(stdout, rows); err != nil {
			return err
		}
	} else {
		printHelperRows(stdout, rows, dryRun)
		if present == 0 && failed == 0 {
			fmt.Fprintln(stdout, "no supported agent is installed: nothing to change")
		}
	}
	if failed > 0 {
		return fmt.Errorf("output-delegate %s: failed for %d of %d agents", action, failed, len(rows))
	}
	return nil
}

// switchHelpers previews first and writes only when something differs, so a
// repeat rewrites no file. changed reports what the preview found.
func switchHelpers(a delegatehost.HostAdapter, storeRoot string, on, dryRun, keepAdvisor bool) (delegatehost.ChangeReport, bool, error) {
	var cfg delegatehost.HostConfig
	run := a.Remove
	if on {
		cfg = loadHostConfig(a, storeRoot)
		if saved := cfg; keepAdvisor && cfg.FixInvertedAdvisor {
			cfg.FixInvertedAdvisor = false
			if !dryRun { // applying saves cfg: put the user's saved choice back
				defer func() { _ = delegatehost.SaveHostConfig(storeRoot, a.Name(), saved) }()
			}
		}
		run = func(dry bool) (delegatehost.ChangeReport, error) { return applyHostConfig(a, storeRoot, cfg, dry) }
	}
	rep, err := run(true)
	if err != nil || dryRun {
		return rep, rep.Changed, err
	}
	// Unchanged still writes when the undo record is out of step: "on" without a
	// record (so "off" can find the files), "off" with one left over.
	if !rep.Changed && delegatehost.HasRecord(a) == on {
		return rep, false, nil
	}
	real, err := run(false)
	return real, rep.Changed, err
}

func printHelperRows(w io.Writer, rows []helperRow, dryRun bool) {
	for _, r := range rows {
		fmt.Fprintf(w, "%-9s %s\n", r.Host, r.Result)
		for _, a := range r.Actions {
			// A preview lists every change; a real run only repeats the warnings.
			if (dryRun && r.Result == "would change") || strings.HasPrefix(a.Summary, "warning:") {
				fmt.Fprintf(w, "  %-6s %s: %s\n", a.Op, a.Target, a.Summary)
			}
		}
		if r.RestartRequired && !dryRun {
			fmt.Fprintf(w, "  restart: %s\n", r.RestartReason)
		}
	}
}

// outputDelegateStatus reads only: "on" is when "off" would have something to undo.
func outputDelegateStatus(reg *delegatehost.Registry, asJSON bool, stdout io.Writer) error {
	var rows []helperRow
	for _, name := range outputDelegateHosts {
		a, err := reg.Get(name)
		if err != nil {
			return err
		}
		row := helperRow{Host: name, Result: "off"}
		installed := delegatehost.Installed(a)
		rep, err := a.Remove(true)
		switch {
		case err != nil:
			row.Result = "failed: " + err.Error()
		case rep.Changed && installed:
			row.Result = "on"
		case rep.Changed:
			row.Result = "on (program not found)"
		case !installed:
			row.Result = "not installed"
		}
		rows = append(rows, row)
	}
	if asJSON {
		return writeHostJSON(stdout, rows)
	}
	printHelperRows(stdout, rows, false)
	fmt.Fprintf(stdout, "\n%s\n", outputDelegateUsage)
	return nil
}
