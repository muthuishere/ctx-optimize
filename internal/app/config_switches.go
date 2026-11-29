package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// printSwitches lists the four on/off switches with their effective value and
// source (default|global|project). A feature held off by "all" names all.
func printSwitches(w io.Writer, st switches.State) {
	for _, k := range switches.Keys {
		r := st.Effective(k)
		v := "off"
		if r.On {
			v = "on"
		}
		note := r.Source
		if r.Key != k {
			note = "all, " + r.Source
		}
		if r.Source == "default" {
			fmt.Fprintf(w, "%s = %s\n", switches.Display(k), v)
		} else {
			fmt.Fprintf(w, "%s = %s  (%s)\n", switches.Display(k), v, note)
		}
	}
}

func switchField(gc *store.GlobalConfig, pc *project.Config, key string, toProject bool) *string {
	if toProject {
		switch key {
		case switches.InputCompression:
			return &pc.InputCompression
		case switches.ImageCompression:
			return &pc.ImageCompression
		case switches.OutputDelegation:
			return &pc.OutputDelegation
		}
		return &pc.All
	}
	switch key {
	case switches.InputCompression:
		return &gc.InputCompression
	case switches.ImageCompression:
		return &gc.ImageCompression
	case switches.OutputDelegation:
		return &gc.OutputDelegation
	}
	return &gc.All
}

// configSwitch is `config <switch-key> [on|off] [--project]`.
func configSwitch(f *flags, storeRoot string, gc *store.GlobalConfig, sc *scope, pc *project.Config, toProject bool, stdout io.Writer) error {
	key := f.args[0]
	if len(f.args) == 1 {
		r := switches.Load(storeRoot, sc.rootDir).Effective(key)
		if r.On {
			fmt.Fprintln(stdout, "on")
		} else {
			fmt.Fprintln(stdout, "off")
		}
		return nil
	}
	v, err := switches.Normalize(f.args[1])
	if err != nil {
		return err
	}
	if toProject {
		file := filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName))
		before := audit.FileHash(file)
		*switchField(gc, pc, key, true) = v
		if err := project.Save(sc.rootDir, pc); err != nil {
			return err
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + key + "=" + v, Target: file,
			BeforeHash: before, AfterHash: audit.FileHash(file)})
		fmt.Fprintf(stdout, "%s = %s  (project: %s — commit it)\n", switches.Display(key), v, file)
		return nil
	}
	file := filepath.Join(storeRoot, "config.json")
	before := audit.FileHash(file)
	*switchField(gc, pc, key, false) = v
	if err := store.SaveGlobalConfig(storeRoot, gc); err != nil {
		return err
	}
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + key + "=" + v, Target: file,
		BeforeHash: before, AfterHash: audit.FileHash(file)})
	fmt.Fprintf(stdout, "%s = %s\n", switches.Display(key), v)
	return nil
}

// tuningKeys is THE table of input-compress settings: the help entry, the
// bare-command listing, the wrong-word error and the accepted words are all
// generated from it, so they cannot drift (TestInputCompressTableAgrees).
// Stored names (dotted CLI spelling, JSON key) are unchanged.
var tuningKeys = []struct{ word, dotted, def, rng, desc string }{
	{"lines", "compress.lines", "25", "whole number, 0 = default", "outputs up to this many lines pass through untouched"},
	{"bytes", "compress.bytes", "8192", "bytes, 0 = default", "...unless longer than this many bytes (long lines)"},
	{"line-bytes", "compress.line_bytes", "400", "bytes, 0 = default", "a preview line longer than this is clipped"},
	{"max-lines", "compress.max_lines", "100", "lines, 0 = default", "preview budget in lines"},
	{"keep-days", "compress.keep_days", "7", "days, 0 = default", "saved outputs older than this are removed"},
	{"max-store-mb", "compress.max_store_mb", "1024", "MB, 0 = default", "saved-output directory cap, oldest removed first"},
	{"image-max-edge", "compress.image_max_edge", "1024", "pixels, 0 = default", "a read image is shrunk to this long edge"},
	{"smart-test-run", "compress.smart.test_run", "true", "true|false", "test-run aware preview"},
	{"smart-diagnostics", "compress.smart.diagnostics", "true", "true|false", "compiler/linter diagnostics preview"},
	{"smart-listing", "compress.smart.listing", "true", "true|false", "file-listing preview"},
	{"smart-collapse", "compress.smart.collapse", "true", "true|false", "collapse repeated lines"},
}

func tuningWords() []string {
	w := make([]string, len(tuningKeys))
	for i, k := range tuningKeys {
		w[i] = k.word
	}
	return w
}

func tuningDotted(word string) (string, bool) {
	for _, k := range tuningKeys {
		if k.word == word {
			return k.dotted, true
		}
	}
	return "", false
}

// inputCompressUsage is the one usage block shared by help and the bare listing.
func inputCompressUsage() string {
	return "  config input-compress on|off [--project|--global]          both text and image (on installs the hooks)\n" +
		"  config input-compress text on|off [--project|--global]     tool-result (text) compression only\n" +
		"  config input-compress image on|off [--project|--global]    image shrinking only\n" +
		"  config input-compress <key> [<value>]                      a setting (global); keys: " + strings.Join(tuningWords(), ", ") + "\n" +
		"  --project writes .ctxoptimize/config.json (committable); --global (the default) the machine config;\n" +
		"  a read with neither flag shows the effective value and its source, with a flag only that file\n"
}

// inputCompressHelp is the config-help block for input-compress, from the same table.
func inputCompressHelp() string {
	pad := strings.Repeat(" ", 30)
	return pad + "input-compress on|off | text on|off | image on|off  — tool-result (text) and\n" +
		pad + "image compression, OFF by default; on installs the hooks (Claude Code,\n" +
		pad + "Devin), off leaves them as pass-through; no value lists everything\n" +
		pad + "input-compress <key> [<value>] — keys: " + strings.Join(tuningWords(), ", ") + "\n" +
		pad + "(on/off take --project (this repo) or --global (default); settings are global)"
}

func printInputCompress(w io.Writer, st switches.State, gc *store.GlobalConfig) {
	for _, k := range []string{switches.InputCompression, switches.ImageCompression} {
		r := st.Effective(k)
		v := "off"
		if r.On {
			v = "on"
		}
		fmt.Fprintf(w, "%s = %s  (%s)\n", switches.Display(k), v, r.Source)
	}
	fmt.Fprintln(w, "\nsettings (global; 0 restores the default):")
	for _, k := range tuningKeys {
		var sb strings.Builder
		cur := k.def
		if err := configCompress([]string{k.dotted}, gc, "", &sb); err == nil {
			cur = strings.TrimSpace(sb.String())
		}
		src := "global"
		if cur == "0" {
			cur, src = k.def, "default"
		} else if cur == k.def {
			src = "default"
		}
		fmt.Fprintf(w, "  input-compress %-18s = %-6s (default %s · %s · %s) %s\n", k.word, cur, k.def, k.rng, src, k.desc)
	}
	fmt.Fprintf(w, "\nusage:\n%s\nresults: ctx-optimize usage --compress · ctx-optimize status\n", inputCompressUsage())
}

// configCompressVerb is `config input-compress [text|image] [on|off] [--project]`:
// "input-compress" is spoken shorthand for the two stored keys input_compression
// (text) and image_compression (image). Turning it on also installs the hooks.
func configCompressVerb(f *flags, storeRoot string, gc *store.GlobalConfig, sc *scope, pc *project.Config, toProject bool, stdout io.Writer) error {
	rest := f.args[1:]
	if len(rest) == 0 { // bare: everything available, self-explaining
		printInputCompress(stdout, switches.Load(storeRoot, sc.rootDir), gc)
		return nil
	}
	if dotted, ok := tuningDotted(rest[0]); ok { // input-compress max-lines [N]
		if toProject {
			return fmt.Errorf("%s is a machine-wide setting — use --global (the default), not --project", rest[0])
		}
		args := append([]string{dotted}, rest[1:]...)
		file := filepath.Join(storeRoot, "config.json")
		before := audit.FileHash(file)
		if err := configCompress(args, gc, storeRoot, stdout); err != nil {
			return err
		}
		if len(args) >= 2 {
			audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + dotted + "=" + args[1], Target: file,
				BeforeHash: before, AfterHash: audit.FileHash(file)})
		}
		return nil
	}
	keys := []string{switches.InputCompression, switches.ImageCompression}
	single := false
	if len(rest) > 0 {
		switch rest[0] {
		case "text":
			keys, single, rest = keys[:1], true, rest[1:]
		case "image":
			keys, single, rest = keys[1:], true, rest[1:]
		default:
			if _, err := switches.Normalize(rest[0]); err != nil {
				return fmt.Errorf("unknown input-compress word %q — use: on, off, text, image, or a tuning key: %s", rest[0], strings.Join(tuningWords(), ", "))
			}
		}
	}
	if len(rest) > 1 {
		return fmt.Errorf("usage: config input-compress [text|image] [on|off] [--project]")
	}
	st := switches.Load(storeRoot, sc.rootDir)
	if len(rest) == 0 {
		for _, k := range keys {
			if f.bools["project"] || f.bools["global"] { // only what that one file holds
				raw, scope := st.Global.Get(k), "global"
				if f.bools["project"] {
					raw, scope = st.Project.Get(k), "project"
				}
				if raw == "" {
					raw = "unset"
				}
				if single {
					fmt.Fprintln(stdout, raw)
				} else {
					fmt.Fprintf(stdout, "%s = %s  (%s file)\n", switches.Display(k), raw, scope)
				}
				continue
			}
			r := st.Effective(k)
			v := "off"
			if r.On {
				v = "on"
			}
			if single {
				fmt.Fprintln(stdout, v)
			} else if r.Source == "default" {
				fmt.Fprintf(stdout, "%s = %s\n", switches.Display(k), v)
			} else {
				fmt.Fprintf(stdout, "%s = %s  (%s)\n", switches.Display(k), v, r.Source)
			}
		}
		return nil
	}
	val, err := switches.Normalize(rest[0])
	if err != nil {
		return err
	}
	for _, k := range keys {
		g := *f
		g.args = []string{k, val}
		if err := configSwitch(&g, storeRoot, gc, sc, pc, toProject, stdout); err != nil {
			return err
		}
	}
	return afterSwitchSet(f, storeRoot, val, stdout)
}

// afterSwitchSet is the host side effect of turning compression on or off:
// on installs the hooks that are missing; off leaves them in place (they pass
// through with reason "disabled"). Never reached from a read.
func afterSwitchSet(f *flags, storeRoot, val string, stdout io.Writer) error {
	if val == "off" {
		fmt.Fprintln(stdout, "hooks stay installed and pass through (reason: disabled); `ctx-optimize uninstall` removes the hook files")
		return nil
	}
	return ensureCompressionHooks(f, storeRoot, stdout)
}

// ensureCompressionHooks installs the compression hooks for every host found
// (Claude Code, Devin CLI), honouring the `hooks` config key. Idempotent.
func ensureCompressionHooks(f *flags, storeRoot string, stdout io.Writer) error {
	gcfg, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return err
	}
	hooksChoice := gcfg.Hooks
	if sc, err := resolveScope(f); err == nil && sc.cfg != nil && sc.cfg.Hooks != "" {
		hooksChoice = sc.cfg.Hooks
	}
	allowed, err := skills.HookPlatforms(hooksChoice)
	if err != nil {
		return err
	}
	manual := "ctx-optimize install --claude --compress   (and --devin)"
	if len(allowed) == 0 {
		fmt.Fprintf(stdout, "hooks = NONE: no hook files written — install them yourself: %s\n", manual)
		return nil
	}
	home, _ := os.UserHomeDir()
	for _, plat := range []string{"claude", "devin"} {
		var found bool
		var settings string
		switch plat {
		case "claude":
			settings = filepath.Join(home, ".claude", "settings.json")
			_, derr := os.Stat(filepath.Join(home, ".claude"))
			found = skills.OnPath("claude") || derr == nil
			if found && !allowed["claude"] {
				fmt.Fprintf(stdout, "claude   hooks skipped (config hooks = %s) — install them yourself: %s\n", strings.ToUpper(orAll(hooksChoice)), manual)
				continue
			}
		case "devin":
			settings, _ = skills.DevinConfigPath()
			found = skills.OnPath("devin")
			if !found && settings != "" {
				_, derr := os.Stat(filepath.Dir(settings))
				found = derr == nil
			}
		}
		if !found {
			fmt.Fprintf(stdout, "%-8s host not found — skipped\n", plat)
			continue
		}
		before := audit.FileHash(settings)
		for _, line := range installLifecycle(plat, true, false) {
			fmt.Fprintf(stdout, "%-8s %s\n", plat, line)
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.hooks " + plat, Target: settings,
			BeforeHash: before, AfterHash: audit.FileHash(settings)})
	}
	return nil
}

// recordDisabled writes the one passthrough row for a switched-off post-tool
// call, with the same host/tool/command labels the live path would have used.
func recordDisabled(args []string, session, tool, command string, resp map[string]any) {
	host, label, cmd := "claude", tool, command
	switch {
	case tool == "exec" && resp != nil:
		host = "devin"
	case tool == "Bash" && resp != nil:
	default: // hookPostToolOther's detection and labelling
		if _, ok := resp["success"].(bool); ok {
			if _, ok := resp["output"].(string); ok {
				host = "devin"
			}
		}
		label, cmd = statsTool(tool), ""
	}
	rec := newHookRec(args, host, session, label, cmd)
	rec.ev.Reason = "disabled"
	rec.flush()
}

// hookSwitchOn answers, for a hook, whether feature key is on from cwd. Two
// small JSON reads, no process. Absent means off (ADR 2026-11-29-switches-default-off).
func hookSwitchOn(args []string, key, cwd string) bool {
	root, err := store.Root(parseFlags(args).strs["store"])
	if err != nil {
		return false // ships dark: an unreadable config never switches anything on
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	return switches.Enabled(root, cwd, key)
}
