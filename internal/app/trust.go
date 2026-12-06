package app

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/trust"
)

// Trust for repo-declared commands (ADR 2026-12-06-config-scope, 10).
//
// A repo's .ctxoptimize/config.json can declare remote.pull, adapter scripts and
// native sources. `up`/`add` run them. They run only for a directory the user
// has approved: <store-root>/trust.json holds, per directory, the sha256 of
// everything declared there (the commands and the content of the scripts they
// name), so a changed command set is untrusted again. A hook never runs a repo
// command; explicit `remote push|pull` typed by the user are untouched.

// declaredCommands lists what a project directory would have the binary run (one
// display line each; empty when nothing is declared) and the hash identifying that set.
func declaredCommands(dir string) (lines []string, hash string) { return trust.Declared(dir) }

// trustBypass is set ONLY by a test that opts in with trustAll(t, true) (trust_test.go) because
// it is about adapters/pulls, not the gate. It defaults to false for every test and no
// production path, flag or environment variable sets it.
var trustBypass bool

// dirTrusted: nothing declared there, or an approval whose hash still matches.
func dirTrusted(storeRoot, dir string) bool {
	if trustBypass {
		return true
	}
	return trust.CommandsTrusted(storeRoot, dir)
}

func recordTrust(storeRoot, dir string) error { return trust.Record(storeRoot, dir) }

// trustPrompt asks once on a terminal; a var so tests can drive it.
var trustPrompt = func(stdout io.Writer, dir string, lines []string) bool {
	if !stdinIsTerminal() { // a pipe, a file, /dev/null (an agent or CI): never ask, never block
		return false
	}
	fmt.Fprintf(stdout, "%s declares commands ctx-optimize would run:\n", dir)
	for _, l := range lines {
		fmt.Fprintf(stdout, "  %s\n", l)
	}
	fmt.Fprint(stdout, "trust this repo and run them? [y/N] ")
	var ans string
	fmt.Fscanln(os.Stdin, &ans)
	return strings.EqualFold(strings.TrimSpace(ans), "y") || strings.EqualFold(strings.TrimSpace(ans), "yes")
}

// untrustedHint is read by agents as well as people, so it never advertises --trust: approving
// is the user's decision, made at a terminal, not something an agent does on their behalf.
const untrustedHint = "ask the user to run: ctx-optimize trust"

// trustDirs are the directories whose declared commands a run in this scope would execute:
// the root, a module_of child's own dir, and every module base under the scope (all of them
// at a root, only the asked one inside a module). One list for up, add and the trust verb,
// so what is gated, what is prompted and what `trust` approves are the same set.
func trustDirs(sc *scope) []string {
	dirs := []string{sc.rootDir}
	if sc.cfgDir != "" && sc.cfgDir != sc.rootDir {
		dirs = append(dirs, sc.cfgDir)
	}
	if len(sc.modules) > 0 {
		if tasks, err := planTasks(sc.rootDir, sc.rootKey, sc.modules, map[string]bool{}); err == nil {
			for _, t := range tasks {
				if sc.kind == scopeModule && t.storeKey != sc.storeKey {
					continue
				}
				dirs = append(dirs, t.base)
			}
		}
	}
	return dirs
}

// trustGate runs at the start of `up` and `add`: for each directory that declares
// commands and is not approved, --trust approves it, a terminal is asked once,
// anything else leaves it untrusted with one notice (the code and markdown graph
// still builds). It never blocks and never fails the verb.
func trustGate(f *flags, storeRoot string, dirs []string, stdout io.Writer) {
	seen := map[string]bool{}
	for _, dir := range dirs {
		rp := realPath(dir)
		if seen[rp] {
			continue
		}
		seen[rp] = true
		lines, _ := declaredCommands(dir)
		if len(lines) == 0 || dirTrusted(storeRoot, dir) {
			continue
		}
		switch {
		case f.bools["trust"] || f.strs["trust"] != "":
			if err := recordTrust(storeRoot, dir); err != nil {
				fmt.Fprintf(stdout, "warning: could not record trust for %s: %v\n", dir, err)
			}
		case trustPrompt(stdout, dir, lines):
			if err := recordTrust(storeRoot, dir); err != nil {
				fmt.Fprintf(stdout, "warning: could not record trust for %s: %v\n", dir, err)
			}
		default:
			fmt.Fprintf(stdout, "skipped (untrusted repo commands in %s): %s\n  %s\n", dir, strings.Join(lines, "; "), untrustedHint)
		}
	}
}

// cmdTrust is `ctx-optimize trust [--path P] [--status|--revoke]`: approve (the act
// of typing it is the consent), inspect or withdraw the approval for the repo at P and,
// at a multi-module root, for every module that declares commands (inside one module,
// for that module).
func cmdTrust(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	type target struct {
		dir   string
		lines []string // commands the binary would run, then what the repo switches on
	}
	var targets []target
	seen := map[string]bool{}
	for _, dir := range trustDirs(sc) {
		rp := realPath(dir)
		if seen[rp] {
			continue
		}
		seen[rp] = true
		lines, _ := declaredCommands(dir)
		lines = append(lines, trust.Sensitive(dir)...)
		if len(lines) > 0 {
			targets = append(targets, target{dir, lines})
		}
	}
	if len(targets) == 0 {
		fmt.Fprintf(stdout, "%s declares no commands (remote.pull, adapters, sources) and switches nothing on: nothing to trust\n", sc.rootDir)
		return nil
	}
	for _, tg := range targets {
		switch {
		case f.bools["revoke"]:
			if err := trust.Revoke(storeRoot, tg.dir); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "trust revoked for %s\n", tg.dir)
		case f.bools["status"]:
			state := "untrusted"
			if trust.Trusted(storeRoot, tg.dir) {
				state = "trusted"
			} else if trust.Changed(storeRoot, tg.dir) {
				state = "untrusted (the declared commands changed since you approved them)"
			}
			fmt.Fprintf(stdout, "%s: %s\n", tg.dir, state)
			for _, l := range tg.lines {
				fmt.Fprintf(stdout, "  %s\n", l)
			}
		default:
			if err := recordTrust(storeRoot, tg.dir); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "trusted %s — up/add may now run:\n", tg.dir)
			for _, l := range tg.lines {
				fmt.Fprintf(stdout, "  %s\n", l)
			}
		}
	}
	return nil
}
