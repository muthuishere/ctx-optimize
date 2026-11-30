package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/gitwt"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/storecap"
)

// storeWords is THE table of the whole-store settings under "config": help,
// the usage error and the accepted words all come from it
// (ADR 2026-11-30-audit-switch-store-cap).
var storeWords = []struct{ word, def, rng, desc string }{
	{"store-max-mb", "5120", "MB, 0 = default", "cap for the WHOLE store root; over it, the least valuable data is deleted (store prune)"},
	{"store-auto-prune", "on", "on|off", "up, add and sync enforce the cap by themselves; off = only store prune --yes does"},
}

func isStoreWord(w string) bool {
	for _, s := range storeWords {
		if s.word == w {
			return true
		}
	}
	return false
}

func storeWordNames() []string {
	n := make([]string, len(storeWords))
	for i, s := range storeWords {
		n[i] = s.word
	}
	return n
}

// storeHelp is the config-help block for the store words.
func storeHelp() string {
	pad := strings.Repeat(" ", 30)
	var b strings.Builder
	for _, s := range storeWords {
		fmt.Fprintf(&b, "%s%s [%s] — %s (default %s, global only)\n", pad, s.word, s.rng, s.desc, s.def)
	}
	return strings.TrimRight(b.String(), "\n")
}

// storeCapBytes is the effective cap of the whole root in bytes.
func storeCapBytes(gc *store.GlobalConfig) int64 {
	mb := storecap.DefaultMaxMB
	if gc != nil && gc.StoreMaxMB > 0 {
		mb = gc.StoreMaxMB
	}
	return int64(mb) << 20
}

func storeAutoPruneOn(gc *store.GlobalConfig) bool {
	return gc == nil || strings.ToLower(gc.StoreAutoPrune) != "off"
}

// configStoreVerb is "config store-max-mb [N]" / "config store-auto-prune [on|off]". Global only.
func configStoreVerb(f *flags, storeRoot string, gc *store.GlobalConfig, toProject bool, stdout io.Writer) error {
	word := f.args[0]
	if toProject {
		return fmt.Errorf("%s is about the whole store root, so it is machine-wide: drop --project", word)
	}
	if len(f.args) == 1 { // read
		if word == "store-max-mb" {
			fmt.Fprintln(stdout, storeCapBytes(gc)>>20)
		} else if storeAutoPruneOn(gc) {
			fmt.Fprintln(stdout, "on")
		} else {
			fmt.Fprintln(stdout, "off")
		}
		return nil
	}
	if len(f.args) > 2 {
		return fmt.Errorf("usage: config %s [value]", word)
	}
	file := filepath.Join(storeRoot, "config.json")
	before := audit.FileHash(file)
	switch word {
	case "store-max-mb":
		n, err := strconv.Atoi(f.args[1])
		if err != nil || n < 0 {
			return fmt.Errorf("store-max-mb wants a whole number of MB (0 = default %d)", storecap.DefaultMaxMB)
		}
		gc.StoreMaxMB = n
		if n == 0 {
			fmt.Fprintf(stdout, "store-max-mb = %d (default)\n", storecap.DefaultMaxMB)
		} else {
			fmt.Fprintf(stdout, "store-max-mb = %d\n", n)
		}
	default:
		v, err := normOnOff(f.args[1])
		if err != nil {
			return err
		}
		gc.StoreAutoPrune = ""
		if v == "off" {
			gc.StoreAutoPrune = "off"
		}
		fmt.Fprintf(stdout, "store-auto-prune = %s\n", v)
	}
	if err := store.SaveGlobalConfig(storeRoot, gc); err != nil {
		return err
	}
	return audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + word + "=" + f.args[1], Target: file,
		BeforeHash: before, AfterHash: audit.FileHash(file)})
}

func normOnOff(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "1", "yes":
		return "on", nil
	case "off", "false", "0", "no":
		return "off", nil
	}
	return "", fmt.Errorf("invalid value %q — use on or off", v)
}

// capProtect is every top-level store name the cap must never delete: the
// store of the repo the command runs in (the whole key, nested modules
// included) and, from a linked worktree, the base repo's store as well.
func capProtect(f *flags) []string {
	sc, err := resolveScope(f)
	if err != nil {
		return nil
	}
	var out []string
	add := func(k string) {
		if k = strings.SplitN(k, "/", 2)[0]; k != "" {
			out = append(out, k)
		}
	}
	add(sc.rootKey)
	add(sc.storeKey)
	if in := gitwt.Find(sc.dir); in.Linked {
		add(strings.TrimSuffix(strings.SplitN(sc.rootKey, "/", 2)[0], wtSuffix(in)))
	}
	return out
}

func capInput(root string, gc *store.GlobalConfig, f *flags) storecap.Input {
	return storecap.Input{Root: root, CapBytes: storeCapBytes(gc), Protect: capProtect(f),
		Orphans: func() []storecap.Orphan {
			var o []storecap.Orphan
			for _, s := range orphanedWorktreeStores(root, "") {
				o = append(o, storecap.Orphan{Key: s.key, Freed: s.freed})
			}
			return o
		}}
}

// rebuildNote is the honest statement printed with every deletion of a store.
const rebuildNote = "graphs and wikis are derived: run `ctx-optimize up` in a repo to rebuild its store (reflections, usage history and anything added with add --json in that store are not rebuilt)"

func printCapPlan(w io.Writer, p *storecap.Plan, verb string) {
	byKind := map[storecap.Kind][]storecap.Item{}
	for _, it := range p.Items {
		byKind[it.Kind] = append(byKind[it.Kind], it)
	}
	for _, k := range []storecap.Kind{storecap.Outputs, storecap.Orphans, storecap.Stores} {
		items := byKind[k]
		if len(items) == 0 {
			continue
		}
		var b int64
		for _, it := range items {
			b += it.Bytes
		}
		fmt.Fprintf(w, "%s %d %s, %s freed\n", verb, len(items), k, humanBytes(b))
		if k != storecap.Outputs {
			for _, it := range items {
				last := it.LastUsed.Format("2006-01-02")
				fmt.Fprintf(w, "  %s  %s  last used %s\n", it.Rel, humanBytes(it.Bytes), last)
			}
		}
	}
}

// cmdStorePrune is "store prune [--yes]": the explicit door of the size cap.
func cmdStorePrune(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) > 0 {
		return fmt.Errorf("store prune takes no argument — it works on the whole store root (use --store DIR to point elsewhere)")
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	if _, serr := os.Stat(root); serr != nil {
		fmt.Fprintln(stdout, "no store root yet — nothing to prune")
		return nil
	}
	gc, _ := store.LoadGlobalConfig(root)
	release, ok := storecap.Lock(root)
	if !ok {
		return fmt.Errorf("another prune is running (lock %s) — try again in a minute", filepath.Join(root, storecap.LockName))
	}
	defer release()
	plan, err := storecap.MakePlan(capInput(root, gc, f))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "store %s: %s in use, cap %s (config store-max-mb)\n", root, humanBytes(plan.Size), humanBytes(plan.CapBytes))
	if !plan.Over() {
		storecap.RecordCheck(root, plan.Size, plan.CapBytes, time.Now())
		fmt.Fprintln(stdout, "under the cap — nothing to delete")
		return nil
	}
	if len(plan.Items) == 0 {
		fmt.Fprintln(stdout, "over the cap, but nothing is eligible: what is left is protected (this repo's store, config, logs, grammars, toolchain) or was used in the last 10 minutes")
		return nil
	}
	if !f.bools["yes"] {
		printCapPlan(stdout, plan, "would delete")
		fmt.Fprintf(stdout, "after that: ~%s (cap %s)\n", humanBytes(plan.After), humanBytes(plan.CapBytes))
		if plan.StillOver {
			fmt.Fprintln(stdout, "still over the cap after everything eligible: raise it with config store-max-mb, or remove stores by hand (store delete)")
		}
		fmt.Fprintln(stdout, rebuildNote)
		fmt.Fprintln(stdout, "dry run — nothing deleted. pass --yes to delete")
		return nil
	}
	res, err := storecap.Apply(plan, "store.prune", time.Now())
	if err != nil {
		return err
	}
	printApplied(stdout, res)
	size, _, _ := storecap.Measure(root)
	storecap.RecordCheck(root, size, plan.CapBytes, time.Now())
	fmt.Fprintf(stdout, "now %s in use (cap %s)\n", humanBytes(size), humanBytes(plan.CapBytes))
	return nil
}

func printApplied(w io.Writer, res *storecap.Result) {
	p := &storecap.Plan{Items: res.Deleted}
	printCapPlan(w, p, "deleted")
	for _, s := range res.Skipped {
		fmt.Fprintf(w, "skipped %s\n", s)
	}
	if hasKind(res.Deleted, storecap.Orphans) || hasKind(res.Deleted, storecap.Stores) {
		fmt.Fprintln(w, rebuildNote)
	}
}

func hasKind(items []storecap.Item, k storecap.Kind) bool {
	for _, it := range items {
		if it.Kind == k {
			return true
		}
	}
	return false
}

// autoStoreCap is the automatic enforcement, run once at the end of a
// successful write verb (up, add, sync). Under the cap it costs one small file
// read (a marker, re-walked at most hourly). It never runs in a hook or on a
// read verb, never fails the verb, and prints one line per kind it deleted.
func autoStoreCap(args []string, stdout io.Writer) {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	if st, serr := os.Stat(root); serr != nil || !st.IsDir() {
		return
	}
	gc, _ := store.LoadGlobalConfig(root)
	if !storeAutoPruneOn(gc) {
		return
	}
	capBytes := storeCapBytes(gc)
	if !storecap.Due(root, capBytes, time.Now()) {
		return
	}
	release, ok := storecap.Lock(root)
	if !ok {
		return // another process is pruning
	}
	defer release()
	plan, err := storecap.MakePlan(capInput(root, gc, f))
	if err != nil {
		return
	}
	if !plan.Over() {
		storecap.RecordCheck(root, plan.Size, capBytes, time.Now())
		return
	}
	fmt.Fprintf(stdout, "store is %s, over its %s cap — pruning (turn off: ctx-optimize config store-auto-prune off)\n", humanBytes(plan.Size), humanBytes(capBytes))
	res, err := storecap.Apply(plan, "store.prune.auto", time.Now())
	if err != nil {
		return
	}
	printApplied(stdout, res)
	size, _, _ := storecap.Measure(root)
	storecap.RecordCheck(root, size, capBytes, time.Now())
	if size > capBytes {
		fmt.Fprintf(stdout, "still %s: what is left is protected or recent — ctx-optimize store prune lists it\n", humanBytes(size))
	}
}
