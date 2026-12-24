package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/projroot"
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
		if r.Source == "default" {
			fmt.Fprintf(w, "%s = %s\n", switches.Display(k), v)
		} else {
			fmt.Fprintf(w, "%s = %s  (%s)\n", switches.Display(k), v, r.Why())
		}
	}
}

// switchKeyList is the switch keys as a user types them, plus output-delegate.
func switchKeyList() string {
	keys := append([]string(nil), switches.Keys...)
	for i, k := range keys {
		if k == switches.OutputDelegation {
			keys[i] = switches.Display(k)
		}
	}
	return strings.Join(append(keys, outputDelegateWord), ", ")
}

// stderrW is where the one-line "source:" note of a single-key read goes: stdout
// stays the bare value scripts parse, the source is still visible to a human.
var stderrW io.Writer = os.Stderr

// sourceNote prints "source: <where>" for a resolved value to stderr.
func sourceNote(storeRoot string, st switches.State, r switches.Resolved) {
	switch r.Source {
	case "project":
		fmt.Fprintf(stderrW, "source: project (%s)\n", filepath.Join(st.ProjectDir, filepath.FromSlash(projroot.RelConfig)))
	case "global":
		fmt.Fprintf(stderrW, "source: %s (%s)\n", r.Why(), filepath.Join(storeRoot, "config.json"))
	default:
		fmt.Fprintln(stderrW, "source: default")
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
		case switches.CompressAudit:
			return &pc.CompressAudit
		case switches.GraphInjection:
			return &pc.GraphInjection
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
	case switches.CompressAudit:
		return &gc.CompressAudit
	case switches.GraphInjection:
		return &gc.GraphInjection
	}
	return &gc.All
}

// shuntWord maps a switch word to the stored compress.shunt_mode and back.
func shuntStored(v string) string {
	switch v {
	case "on":
		return "route"
	case "off":
		return "off"
	}
	return ""
}

func compressOf(gc *store.GlobalConfig, pc *project.Config, toProject bool) *store.CompressConfig {
	if toProject {
		if pc.Compress == nil {
			pc.Compress = &store.CompressConfig{}
		}
		return pc.Compress
	}
	if gc.Compress == nil {
		gc.Compress = &store.CompressConfig{}
	}
	return gc.Compress
}

// configSwitch is `config <switch-key> [on|off|unset|inherit] [--project|--global]`.
// unset/inherit deletes the key from that ONE file. A read prints the bare
// effective value (stdout) and its source (stderr); with --project or --global
// it prints what that one file holds.
func configSwitch(f *flags, storeRoot string, gc *store.GlobalConfig, sc *scope, pc *project.Config, toProject bool, stdout io.Writer) error {
	key := f.args[0]
	if len(f.args) == 1 {
		st := switches.Load(storeRoot, sc.rootDir)
		if f.bools["project"] || f.bools["global"] {
			raw := st.Global.Get(key)
			if f.bools["project"] {
				raw = st.ProjectRaw.Get(key)
			}
			if raw == "" {
				raw = "unset"
			}
			fmt.Fprintln(stdout, raw)
			return nil
		}
		r := st.Effective(key)
		fmt.Fprintln(stdout, onOffWord(r.On))
		sourceNote(storeRoot, st, r)
		return nil
	}
	v, err := switches.NormalizeOrUnset(f.args[1])
	if err != nil {
		return err
	}
	set := func() {
		if key == switches.Shunt {
			compressOf(gc, pc, toProject).ShuntMode = shuntStored(v)
			return
		}
		*switchField(gc, pc, key, toProject) = v
	}
	shown := v
	if v == "" {
		shown = "unset (inherits)"
	}
	var file string
	if toProject {
		file = filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName))
		before := audit.FileHash(file)
		set()
		if err := project.Save(sc.rootDir, pc); err != nil {
			return err
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + key + "=" + shown + " --project", Target: file,
			BeforeHash: before, AfterHash: audit.FileHash(file)})
		fmt.Fprintf(stdout, "%s = %s  (project: %s — commit it)\n", switches.Display(key), shown, file)
	} else {
		file = filepath.Join(storeRoot, "config.json")
		before := audit.FileHash(file)
		set()
		if err := store.SaveGlobalConfig(storeRoot, gc); err != nil {
			return err
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + key + "=" + shown, Target: file,
			BeforeHash: before, AfterHash: audit.FileHash(file)})
		fmt.Fprintf(stdout, "%s = %s\n", switches.Display(key), shown)
	}
	if v != "" && key != switches.All {
		if why := switches.Load(storeRoot, sc.rootDir).Unreachable(key, v == "on"); why != "" {
			fmt.Fprintf(stdout, "note: %s\n", why)
		}
	}
	return nil
}

func onOffWord(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// tuningKeys is THE table of input-compress settings: the help entry, the
// bare-command listing, the wrong-word error and the accepted words are all
// generated from it, so they cannot drift (TestInputCompressTableAgrees).
// Stored names (dotted CLI spelling, JSON key) are unchanged.
var tuningKeys = []struct {
	word, dotted, def, rng, desc string
	proj                         bool // may be set per repo (--project); false = store-wide, global only
}{
	{"lines", "compress.lines", "25", "whole number, 0 = default", "outputs up to this many lines pass through untouched", true},
	{"bytes", "compress.bytes", "8192", "bytes, 0 = default", "...unless longer than this many bytes (long lines)", true},
	{"line-bytes", "compress.line_bytes", "400", "bytes, 0 = default", "a preview line longer than this is clipped", true},
	{"max-lines", "compress.max_lines", "100", "lines, 0 = default", "preview budget in lines", true},
	{"keep-days", "compress.keep_days", "7", "days, 0 = default", "saved outputs older than this are removed", false},
	{"max-store-mb", "compress.max_store_mb", "1024", "MB, 0 = default", "saved-output directory cap, oldest removed first (the whole store root has its own cap: config store-max-mb)", false},
	{"image-max-edge", "compress.image_max_edge", "1024", "pixels, 0 = default", "a read image is shrunk to this long edge", true},
	{"image-mode", "compress.image_mode", "shrink", "off|shrink|ocr", "what the hook gives a read image: shrink = a smaller copy, ocr = an OCR card with a menu of copies (opt-in; falls back to shrink on any problem)", true},
	{"agy-image", "compress.agy_image", "off", "on|off", "EXPERIMENTAL, agy only: shrink an image the agent reads inside the workspace; skipped whenever a read deny/ask rule exists; no token saving measured; machine-only", false},
	{"image-ocr-engine", "compress.image_ocr_engine", "auto", "auto|os|command", "auto = the OS OCR (macOS, Windows, WSL via Windows), else your command, else shrink", true},
	{"image-ocr-command", "compress.image_ocr_command", "(none)", "template with {{file}}", "your OCR program, e.g. \"tesseract {{file}} - tsv\"; run without a shell; machine-only (a repo cannot choose a program to run)", false},
	{"image-ocr-format", "compress.image_ocr_format", "text", "text|json|tesseract-tsv", "how your OCR command's output is read", true},
	{"image-ocr-timeout-ms", "compress.image_ocr_timeout_ms", "5000", "ms, 0 = default", "an OCR run longer than this falls back to shrink", true},
	{"image-variants", "compress.image_variants", "25,50", "percentages", "pixel copies offered on the card (the recommended and the full copy are always added)", true},
	{"image-small-floor", "compress.image_small_floor", "25", "percent, 0 = default", "the recommended copy is never smaller than this", true},
	{"image-gray", "compress.image_gray", "(none)", "percentages", "percentages that also get a grayscale copy (fewer bytes, same tokens)", true},
	{"shunt-mode", "compress.shunt_mode", "off", "off|route", "OPT-IN gate: a whole Read or cat/less of a large file is denied with a pointer to the cheap ctx-scout subagent (route installs the Claude, Devin and OpenCode hooks; off passes through). Needs: ctx-optimize delegate <host> on", true},
	{"shunt-lines", "compress.shunt_lines", "350", "lines, 0 = default", "shunt-mode: a whole read of a file over this many lines is routed", true},
	{"shunt-bytes", "compress.shunt_bytes", "65536", "bytes, 0 = default", "shunt-mode: ...or over this many bytes (catches minified one-liners)", true},
	{"smart-test-run", "compress.smart.test_run", "true", "true|false", "test-run aware preview", true},
	{"smart-diagnostics", "compress.smart.diagnostics", "true", "true|false", "compiler/linter diagnostics preview", true},
	{"smart-listing", "compress.smart.listing", "true", "true|false", "file-listing preview", true},
	{"smart-collapse", "compress.smart.collapse", "true", "true|false", "collapse repeated lines", true},
}

// switchWords is THE table of the on/off words after "input-compress": the
// usage block, the config help, the bare listing, the wrong-word error and the
// accepted words are all generated from it (TestInputCompressTableAgrees).
var switchWords = []struct{ word, key, desc string }{
	{"text", switches.InputCompression, "tool-result (text) compression only"},
	{"image", switches.ImageCompression, "image shrinking only"},
	{"audit", switches.CompressAudit, "measurement rows in compress.ndjson (usage --compress), OFF by default; not the mutation log (the log verb)"},
}

func switchWordNames() []string {
	w := make([]string, len(switchWords))
	for i, s := range switchWords {
		w[i] = s.word
	}
	return w
}

func switchWordKey(word string) (string, bool) {
	for _, s := range switchWords {
		if s.word == word {
			return s.key, true
		}
	}
	return "", false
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
	var sb strings.Builder
	sb.WriteString("  config input-compress on|off [--project|--global]          both text and image (on installs the hooks)\n")
	for _, s := range switchWords {
		fmt.Fprintf(&sb, "  config input-compress %-6s on|off [--project|--global]    %s\n", s.word, s.desc)
	}
	return sb.String() +
		"  config input-compress <key> [<value>]                      a setting (global); keys: " + strings.Join(tuningWords(), ", ") + "\n" +
		"  --project writes .ctxoptimize/config.json (committable); --global (the default) the machine config;\n" +
		"  a read with neither flag shows the effective value and its source, with a flag only that file\n"
}

// inputCompressHelp is the config-help block for input-compress, from the same table.
func inputCompressHelp() string {
	pad := strings.Repeat(" ", 30)
	return pad + "input-compress on|off | " + strings.Join(switchWordNames(), " on|off | ") + " on|off  — tool-result (text) and\n" +
		pad + "image compression, OFF by default; on installs the hooks (Claude Code,\n" +
		pad + "Devin, and other supported hosts), off leaves them as pass-through; no value lists everything.\n" +
		pad + "audit = the measurement rows behind usage --compress (OFF by default,\n" +
		pad + "no hot-path cost when off); it is not the mutation log (the log verb)\n" +
		pad + "input-compress <key> [<value>] — keys: " + strings.Join(tuningWords(), ", ") + "\n" +
		pad + "(--project = this repo, --global = machine, the default; keep-days and max-store-mb are machine-only)"
}

func printInputCompress(w io.Writer, st switches.State, gc *store.GlobalConfig, pc *project.Config) {
	for _, k := range []string{switches.InputCompression, switches.ImageCompression, switches.CompressAudit} {
		r := st.Effective(k)
		v := "off"
		if r.On {
			v = "on"
		}
		fmt.Fprintf(w, "%s = %s  (%s)\n", switches.Display(k), v, r.Source)
	}
	fmt.Fprintln(w, "\nsettings (0 restores the default; \"repo\" words accept --project, \"machine\" words are global only):")
	for _, k := range tuningKeys {
		cur, src := effectiveTuning(gc, pc, k.word, k.dotted)
		if src == "default" {
			cur = k.def
		}
		scope := "machine"
		if k.proj {
			scope = "repo"
		}
		fmt.Fprintf(w, "  input-compress %-18s = %-6s (default %s · %s · %s · %s) %s\n", k.word, cur, k.def, k.rng, scope, src, k.desc)
	}
	fmt.Fprintf(w, "\nusage:\n%s\nresults: ctx-optimize usage --compress · ctx-optimize status\n", inputCompressUsage())
}

// configCompressVerb is `config input-compress [text|image] [on|off] [--project]`:
// "input-compress" is spoken shorthand for the two stored keys input_compression
// (text) and image_compression (image). Turning it on also installs the hooks.
func configCompressVerb(f *flags, storeRoot string, gc *store.GlobalConfig, sc *scope, pc *project.Config, toProject bool, stdout io.Writer) error {
	rest := f.args[1:]
	if len(rest) == 0 { // bare: everything available, self-explaining
		printInputCompress(stdout, switches.Load(storeRoot, sc.rootDir), gc, pc)
		return nil
	}
	if len(rest) == 2 && rest[0] == "image" && rest[1] == "ocr-check" {
		return cmdOCRCheck(storeRoot, stdout)
	}
	if dotted, ok := tuningDotted(rest[0]); ok { // input-compress max-lines [N]
		return configTuning(f, rest, dotted, storeRoot, gc, sc, pc, toProject, stdout)
	}
	keys := []string{switches.InputCompression, switches.ImageCompression}
	single := false
	if len(rest) > 0 {
		if k, ok := switchWordKey(rest[0]); ok {
			keys, single, rest = []string{k}, true, rest[1:]
		} else if _, err := switches.NormalizeOrUnset(rest[0]); err != nil {
			return fmt.Errorf("unknown input-compress word %q — use: on, off, unset, %s, or a tuning key: %s", rest[0], strings.Join(switchWordNames(), ", "), strings.Join(tuningWords(), ", "))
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
					raw, scope = st.ProjectRaw.Get(k), "project"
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
				sourceNote(storeRoot, st, r)
			} else if r.Source == "default" {
				fmt.Fprintf(stdout, "%s = %s\n", switches.Display(k), v)
			} else {
				fmt.Fprintf(stdout, "%s = %s  (%s)\n", switches.Display(k), v, r.Why())
			}
		}
		return nil
	}
	val, err := switches.NormalizeOrUnset(rest[0])
	if err != nil {
		return err
	}
	word := val
	if word == "" {
		word = "unset"
	}
	for _, k := range keys {
		g := *f
		g.args = []string{k, word}
		if err := configSwitch(&g, storeRoot, gc, sc, pc, toProject, stdout); err != nil {
			return err
		}
	}
	if single && keys[0] == switches.CompressAudit { // measurement only: nothing to install
		return nil
	}
	return afterSwitchSet(f, storeRoot, val, toProject, stdout)
}

// afterSwitchSet is the host side effect of turning compression on or off. Only
// a GLOBAL on installs: a --project setting prints what a global one would install.
// on installs the hooks that are missing; off leaves them in place (they pass
// through with reason "disabled"). Never reached from a read.
func afterSwitchSet(f *flags, storeRoot, val string, toProject bool, stdout io.Writer) error {
	if val == "" { // unset: nothing to install or remove
		return nil
	}
	if toProject { // a project setting never edits the machine-wide host config (ADR 2026-12-06-config-scope, 6)
		fmt.Fprintln(stdout, "hooks are machine-wide, so a project setting does not install them. Hooks that are already installed apply this repo's setting by the working directory.")
		if val == "on" {
			fmt.Fprintln(stdout, "to install them (once, for every repo): ctx-optimize config input-compress on   (or ctx-optimize install --claude --compress, and --devin)")
		}
		return nil
	}
	if val == "off" {
		fmt.Fprintln(stdout, "hooks stay installed and pass through (reason: disabled); `ctx-optimize uninstall` removes the hook files")
		return nil
	}
	return ensureCompressionHooks(f, storeRoot, stdout)
}

// ensureCompressionHooks installs the compression hooks for every host found
// (Claude Code, Devin CLI, Karya), honouring the `hooks` config key. Idempotent.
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
	for _, plat := range []string{"claude", "devin", "karya", "opencode", "copilot", "agy"} {
		if !f.hostWanted(plat) {
			continue
		}
		var found bool
		var settings string
		switch plat {
		case "claude":
			settings = skills.ClaudeSettingsPath(home)
			_, derr := os.Stat(filepath.Dir(settings))
			found = skills.OnPath("claude") || derr == nil
			if found && !allowed["claude"] {
				fmt.Fprintf(stdout, "claude   hooks skipped (config hooks = %s) — install them yourself: %s\n", strings.ToUpper(orAll(hooksChoice)), manual)
				continue
			}
		case "karya":
			// Karya has its own hook file; like Claude's it is written only when the
			// hooks setting allows it (ALL). Found = karya on PATH or ~/.karya exists.
			settings, _ = skills.KaryaConfigPath()
			found = skills.KaryaFound()
			if found && !allowed["karya"] {
				fmt.Fprintf(stdout, "host     hooks skipped (config hooks = %s) — install them yourself: %s\n", strings.ToUpper(orAll(hooksChoice)), manual)
				continue
			}
		case "copilot":
			// Copilot CLI's compress hook file lives in its user-level hooks directory;
			// written only when the hooks setting allows Copilot (ALL or AGENTS).
			if dir, derr := skills.CopilotHooksDir(); derr == nil {
				settings = filepath.Join(dir, "ctx-optimize-compress.json")
			}
			found = skills.CopilotFound()
			if found && !allowed["copilot"] {
				fmt.Fprintf(stdout, "copilot  hooks skipped (config hooks = %s) — install them yourself: ctx-optimize install --copilot --compress\n", strings.ToUpper(orAll(hooksChoice)))
				continue
			}
		case "agy":
			// AGY (EXPERIMENTAL, ADR 2026-12-07-agy-host): one owner entry in
			// ~/.gemini/config/hooks.json, written only when hooks = ALL.
			settings, _ = skills.AgyHooksPath()
			found = skills.AgyFound()
			if found && !allowed["agy"] {
				fmt.Fprintf(stdout, "agy      hooks skipped (config hooks = %s) — they are written only with hooks = ALL\n", strings.ToUpper(orAll(hooksChoice)))
				continue
			}
		case "opencode":
			// OpenCode's plugin is written under the same gate as Karya's file
			// (hooks = ALL); found = on PATH, ~/.opencode/bin or its config dir.
			settings, _ = skills.OpenCodePluginPath()
			found = skills.OpenCodeFound()
			if found && !allowed["opencode"] {
				fmt.Fprintf(stdout, "opencode hooks skipped (config hooks = %s) — install them yourself: ctx-optimize install --opencode --compress\n", strings.ToUpper(orAll(hooksChoice)))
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
			if plat != "karya" && plat != "opencode" && plat != "copilot" && plat != "agy" { // the newer adapters stay silent when their host is absent
				fmt.Fprintf(stdout, "%-8s host not found — skipped\n", plat)
			}
			continue
		}
		label := plat
		if plat == "karya" {
			label = "host"
		}
		before := audit.FileHash(settings)
		for _, line := range installLifecycle(plat, true, false) {
			if plat == "karya" {
				line = strings.ReplaceAll(line, settings, "host config")
			}
			fmt.Fprintf(stdout, "%-8s %s\n", label, line)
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
	rec := newHookRec(args, host, session, label, cmd) // a no-op recorder while audit is off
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

// tuningLabel spells a dotted key as the user-facing word, for echoes.
func tuningLabel(dotted string) string {
	for _, k := range tuningKeys {
		if k.dotted == dotted {
			return "input-compress " + k.word
		}
	}
	return dotted
}

func tuningProj(word string) bool {
	for _, k := range tuningKeys {
		if k.word == word {
			return k.proj
		}
	}
	return false
}

// tuningValue reads one setting from a CompressConfig ("" when it holds none).
func tuningValue(c *store.CompressConfig, dotted string) string {
	if c == nil {
		return ""
	}
	cp := *c
	var sb strings.Builder
	if err := configCompressIn([]string{dotted}, &cp, nil, func(s string) string { return s }, &sb); err != nil {
		return ""
	}
	return strings.TrimSpace(sb.String())
}

// configTuning is `config input-compress <word> [value] [--project|--global]`.
// Set: global by default, --project writes the repo's config (only for the
// per-result words). Read: no flag = effective (project beats global), a flag = that file only.
func configTuning(f *flags, rest []string, dotted, storeRoot string, gc *store.GlobalConfig, sc *scope, pc *project.Config, toProject bool, stdout io.Writer) error {
	args := append([]string{dotted}, rest[1:]...)
	if len(args) == 2 && (strings.EqualFold(args[1], "unset") || strings.EqualFold(args[1], "inherit")) {
		args[1] = "0" // a tuning key's 0 restores the default; string keys reset on ""
		if !strings.HasPrefix(dotted, "compress.smart.") && isStringTuning(dotted) {
			args[1] = ""
		}
	}
	if dotted == "compress.image_mode" && len(args) == 2 && args[1] == "ocr" {
		if err := checkImageModeSet(storeRoot, pc, sc.rootDir); err != nil {
			return err
		}
	}
	if len(args) == 1 { // read
		g := tuningValue(gc.Compress, dotted)
		switch {
		case f.bools["project"]:
			fmt.Fprintln(stdout, orZero(tuningValue(pc.Compress, dotted)))
		case f.bools["global"]:
			fmt.Fprintln(stdout, orZero(g))
		default:
			v, src := effectiveTuning(gc, pc, rest[0], dotted)
			fmt.Fprintln(stdout, orZero(v))
			switch src {
			case "project":
				fmt.Fprintf(stderrW, "source: project (%s)\n", filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName)))
			case "global":
				fmt.Fprintf(stderrW, "source: global (%s)\n", filepath.Join(storeRoot, "config.json"))
			case tuningVetoed:
				fmt.Fprintf(stderrW, "source: %s (this repo says ocr; %s)\n", tuningVetoed, filepath.Join(storeRoot, "config.json"))
			default:
				fmt.Fprintln(stderrW, "source: default")
			}
		}
		return nil
	}
	if toProject {
		if !tuningProj(rest[0]) {
			return fmt.Errorf("%s is store-wide (it applies to the whole saved-output store) — set it with --global (the default), not --project", rest[0])
		}
		if pc.Compress == nil {
			pc.Compress = &store.CompressConfig{}
		}
		file := filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName))
		before := audit.FileHash(file)
		save := func() error { return project.Save(sc.rootDir, pc) }
		if err := configCompressIn(args, pc.Compress, save, func(s string) string { return tuningLabel(s) + " (project)" }, stdout); err != nil {
			return err
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + dotted + "=" + args[1] + " --project", Target: file,
			BeforeHash: before, AfterHash: audit.FileHash(file)})
		if dotted == "compress.image_mode" && args[1] == "ocr" && gc.Compress != nil && gc.Compress.ImageMode == "off" {
			fmt.Fprintf(stdout, "note: effective value stays off — a global image-mode off is a machine veto over a project ocr (set the global to something else, or unset it, to allow this repo)\n")
		}
		return afterShuntMode(f, dotted, args[1], storeRoot, true, stdout)
	}
	file := filepath.Join(storeRoot, "config.json")
	before := audit.FileHash(file)
	if gc.Compress == nil {
		gc.Compress = &store.CompressConfig{}
	}
	save := func() error { return store.SaveGlobalConfig(storeRoot, gc) }
	if err := configCompressIn(args, gc.Compress, save, tuningLabel, stdout); err != nil {
		return err
	}
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + dotted + "=" + args[1], Target: file,
		BeforeHash: before, AfterHash: audit.FileHash(file)})
	return afterShuntMode(f, dotted, args[1], storeRoot, false, stdout)
}

// afterShuntMode is the host side effect of shunt-mode route: install the Claude
// gate hook (once, idempotent) and say plainly whether the worker it routes to
// exists. off leaves the hook installed and passing through. Never reached
// from a read.
func afterShuntMode(f *flags, dotted, val, storeRoot string, toProject bool, stdout io.Writer) error {
	if dotted == "compress.agy_image" {
		// the agy PreToolUse entry exists only while this is on
		p, changed, err := skills.SyncAgyImageHook()
		if err != nil {
			return err
		}
		if changed {
			fmt.Fprintf(stdout, "agy      hook file updated: %s\n", p)
		}
		return nil
	}
	if dotted != "compress.shunt_mode" || val != "route" {
		return nil
	}
	if toProject {
		fmt.Fprintln(stdout, "the shunt hook is machine-wide, so a project setting does not install it. To install it (once): ctx-optimize config shunt on   — and ctx-optimize delegate claude on for the ctx-scout worker it routes to.")
		return nil
	}
	if err := ensureShuntHook(f, storeRoot, stdout); err != nil {
		return err
	}
	if !f.hostWanted("agy") {
		return nil
	}
	return ensureShuntHookAgy(storeRoot, stdout)
}

// tuningSet: does this config hold an explicit value for the key?
func tuningSet(c *store.CompressConfig, dotted string) bool {
	if c == nil {
		return false
	}
	if strings.HasPrefix(dotted, "compress.smart.") {
		if c.Smart == nil {
			return false
		}
		switch dotted {
		case "compress.smart.test_run":
			return c.Smart.TestRun != nil
		case "compress.smart.diagnostics":
			return c.Smart.Diagnostics != nil
		case "compress.smart.listing":
			return c.Smart.Listing != nil
		case "compress.smart.collapse":
			return c.Smart.Collapse != nil
		}
		return false
	}
	v := tuningValue(c, dotted)
	return v != "" && v != "0"
}

// tuningVetoed is the source label of a tuning value a global setting overrode.
const tuningVetoed = "vetoed by global off"

// effectiveTuning: the repo's value when it holds one (per-result words only), else the global one.
func effectiveTuning(gc *store.GlobalConfig, pc *project.Config, word, dotted string) (string, string) {
	// Machine veto (ADR 2026-12-06-config-scope, 2): a repo cannot turn OCR on over a global image-mode off.
	// withProject (what the hook uses) applies the same rule; the answer shown here must match it.
	if dotted == "compress.image_mode" && pc != nil && pc.Compress != nil && pc.Compress.ImageMode == "ocr" &&
		gc.Compress != nil && gc.Compress.ImageMode == "off" {
		return "off", tuningVetoed
	}
	if pc != nil && tuningProj(word) && tuningSet(pc.Compress, dotted) {
		return tuningValue(pc.Compress, dotted), "project"
	}
	if tuningSet(gc.Compress, dotted) {
		return tuningValue(gc.Compress, dotted), "global"
	}
	return "", "default"
}

func orZero(v string) string {
	if v == "" {
		return "0"
	}
	return v
}
