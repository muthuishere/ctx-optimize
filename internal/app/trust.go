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

// trustBypass is set ONLY by this package's TestMain, so the many gather tests that
// are about something else keep running their fixtures' adapters and pulls; the trust
// tests turn it off. No production path, flag or environment variable sets it.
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
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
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

const untrustedHint = "run: ctx-optimize trust   (reviews and approves them; or pass --trust to up/add)"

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
// of typing it is the consent), inspect or withdraw the approval for the repo at P.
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
	dir := sc.rootDir
	lines, _ := declaredCommands(dir)
	if len(lines) == 0 {
		fmt.Fprintf(stdout, "%s declares no commands (remote.pull, adapters, sources): nothing to trust\n", dir)
		return nil
	}
	switch {
	case f.bools["revoke"]:
		if err := trust.Revoke(storeRoot, dir); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "trust revoked for %s\n", dir)
		return nil
	case f.bools["status"]:
		state := "untrusted"
		if dirTrusted(storeRoot, dir) {
			state = "trusted"
		} else if trust.Changed(storeRoot, dir) {
			state = "untrusted (the declared commands changed since you approved them)"
		}
		fmt.Fprintf(stdout, "%s: %s\n", dir, state)
		for _, l := range lines {
			fmt.Fprintf(stdout, "  %s\n", l)
		}
		return nil
	}
	if err := recordTrust(storeRoot, dir); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "trusted %s — up/add may now run:\n", dir)
	for _, l := range lines {
		fmt.Fprintf(stdout, "  %s\n", l)
	}
	return nil
}
