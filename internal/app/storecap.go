package app

import (
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/extract/code"
	"github.com/muthuishere/ctx-optimize/internal/gitwt"
	"github.com/muthuishere/ctx-optimize/internal/grammar"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/storecap"
)

// storeWords is THE table of the whole-store settings under "config": help,
// the usage error and the accepted words all come from it
// (ADR 2026-11-30-audit-switch-store-cap).
var storeWords = []struct{ word, def, rng, desc string }{
	{"store-max", "5% of disk, at most 3GB", "5% | 2GB | 800MB | default", "limit for everything ctx-optimize writes; over it, the least valuable data is deleted (see: store)"},
	{"store-max-mb", "3072", "MB, 0 = default", "the same limit in MB"},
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

// diskTotal is a seam: the size in bytes of the disk holding dir, 0 = unknown.
var diskTotal = diskBytes

// storeLimit is the effective limit on everything we write.
type storeLimitValue struct {
	bytes     int64
	isDefault bool   // nobody set one
	desc      string // how it was arrived at
}

var limitSize = regexp.MustCompile(`^(\d+(?:\.\d+)?)(MB|GB|TB)$`)
var limitPercent = regexp.MustCompile(`^(\d+(?:\.\d+)?)%$`)

// parseStoreMax reads "5%", "2GB" or "800MB": one of pct (0..100] or bytes.
func parseStoreMax(v string) (pct float64, bytes int64, err error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(v), " ", ""))
	bad := fmt.Errorf("invalid limit %q — use a percentage of the disk (5%%) or a size (2GB, 800MB)", v)
	if m := limitPercent.FindStringSubmatch(s); m != nil {
		pct, _ = strconv.ParseFloat(m[1], 64)
		if pct <= 0 || pct > 100 {
			return 0, 0, bad
		}
		return pct, 0, nil
	}
	if m := limitSize.FindStringSubmatch(s); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		n *= float64(int64(1) << map[string]int{"MB": 20, "GB": 30, "TB": 40}[m[2]])
		if n < 1<<20 || n > 1<<60 {
			return 0, 0, bad
		}
		return 0, int64(n), nil
	}
	return 0, 0, bad
}

// storeLimit: store-max, else store-max-mb, else 5% of the disk that holds the
// store and never more than 3 GB. An error means a limit was set that we cannot
// read: nothing may be deleted on a guess.
func storeLimit(root string, gc *store.GlobalConfig) (storeLimitValue, error) {
	if gc != nil && gc.StoreMax != "" {
		pct, b, err := parseStoreMax(gc.StoreMax)
		if err != nil {
			return storeLimitValue{}, fmt.Errorf("store-max: %w", err)
		}
		if pct > 0 {
			disk := diskTotal(root)
			if disk <= 0 {
				return storeLimitValue{}, fmt.Errorf("store-max is %s but the size of the disk cannot be read: set a size instead", gc.StoreMax)
			}
			b = max(int64(pct/100*float64(disk)), 1)
		}
		return storeLimitValue{bytes: b, desc: "store-max " + gc.StoreMax}, nil
	}
	if gc != nil && gc.StoreMaxMB > 0 {
		return storeLimitValue{bytes: int64(gc.StoreMaxMB) << 20, desc: fmt.Sprintf("store-max-mb %d", gc.StoreMaxMB)}, nil
	}
	l := storeLimitValue{bytes: storecap.DefaultMaxMB << 20, isDefault: true, desc: "default: 5% of the disk, at most 3 GB"}
	if disk := diskTotal(root); disk > 0 {
		l.bytes = max(min(l.bytes, disk/20), 1)
	}
	return l, nil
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
		switch l, err := storeLimit(storeRoot, gc); {
		case word != "store-auto-prune" && err != nil:
			return err
		case word == "store-max-mb":
			fmt.Fprintln(stdout, l.bytes>>20)
		case word == "store-max":
			fmt.Fprintf(stdout, "%s (%s)\n", humanBytes(l.bytes), l.desc)
		default:
			if storeAutoPruneOn(gc) {
				fmt.Fprintln(stdout, "on")
			} else {
				fmt.Fprintln(stdout, "off")
			}
		}
		return nil
	}
	if len(f.args) > 2 {
		return fmt.Errorf("usage: config %s [value]", word)
	}
	file := filepath.Join(storeRoot, "config.json")
	before := audit.FileHash(file)
	switch word {
	case "store-max":
		v := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(f.args[1]), " ", ""))
		if v == "DEFAULT" || v == "0" {
			v = ""
		} else if _, _, err := parseStoreMax(v); err != nil {
			return err
		}
		gc.StoreMax, gc.StoreMaxMB = v, 0 // the last one set wins
		l, err := storeLimit(storeRoot, gc)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "store-max = %s (%s)\n", humanBytes(l.bytes), l.desc)
	case "store-max-mb":
		n, err := strconv.Atoi(f.args[1])
		if err != nil || n < 0 || n > 1<<30 {
			return fmt.Errorf("store-max-mb wants a whole number of MB (0 = default, at most %d)", storecap.DefaultMaxMB)
		}
		gc.StoreMaxMB, gc.StoreMax = n, ""
		if n == 0 {
			fmt.Fprintf(stdout, "store-max-mb = 0 (default: 5%% of the disk, at most %d)\n", storecap.DefaultMaxMB)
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

// ourFolders are the places outside the store root that we write to, each
// asked of the same code that writes there.
func ourFolders() storecap.Folders {
	f := storecap.Folders{Cache: code.CompilationCacheDir(), Temp: os.TempDir()}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		f.Toolchain = grammar.ToolchainDir(home)
	}
	images := filepath.Join(os.TempDir(), copilotImageDirName())
	if st, err := os.Lstat(images); err == nil && copilotDirTrusted(st) {
		f.Copilot = filepath.Join(images, "artifacts")
	}
	return f
}

func capInput(root string, gc *store.GlobalConfig, capBytes int64, f *flags) storecap.Input {
	keep := 0
	if gc != nil && gc.Compress != nil {
		keep = gc.Compress.KeepDays
	}
	return storecap.Input{Root: root, CapBytes: capBytes, Protect: capProtect(f), Folders: ourFolders(), KeepDays: keep,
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

type capGroup struct {
	Kind  storecap.Kind `json:"kind"`
	Count int           `json:"items"`
	Bytes int64         `json:"bytes"`
	items []storecap.Item
}

// groupItems sums a plan's items by kind, in deletion order.
func groupItems(items []storecap.Item) []capGroup {
	out := []capGroup{}
	for _, k := range storecap.Kinds {
		g := capGroup{Kind: k}
		for _, it := range items {
			if it.Kind == k {
				g.Count++
				g.Bytes += it.Bytes
				g.items = append(g.items, it)
			}
		}
		if g.Count > 0 {
			out = append(out, g)
		}
	}
	return out
}

func printCapPlan(w io.Writer, p *storecap.Plan, verb string) {
	for _, g := range groupItems(p.Items) {
		fmt.Fprintf(w, "%s %d %s, %s freed\n", verb, g.Count, g.Kind, humanBytes(g.Bytes))
		if g.Kind == storecap.Orphans || g.Kind == storecap.Stores {
			for _, it := range g.items {
				fmt.Fprintf(w, "  %s  %s  last used %s\n", it.Rel, humanBytes(it.Bytes), it.LastUsed.Format("2006-01-02"))
			}
		}
	}
}

// cmdStoreReport is bare "store [--json]": what takes the space, the limit and
// what would go next. It reads only.
func cmdStoreReport(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) > 0 {
		return fmt.Errorf("unknown store subcommand %q — only: delete, gc, prune", f.args[0])
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	gc, err := store.LoadGlobalConfig(root)
	if err != nil {
		return err
	}
	l, lerr := storeLimit(root, gc)
	capBytes := l.bytes
	if lerr != nil {
		capBytes = math.MaxInt64
	}
	plan, err := storecap.MakePlan(capInput(root, gc, capBytes, f))
	if err != nil {
		return err
	}
	next := groupItems(plan.Items)
	if !plan.Over() { // under: name the first kind that would go
		all, err := storecap.MakePlan(capInput(root, gc, 1, f))
		if err != nil {
			return err
		}
		if next = groupItems(all.Items); len(next) > 1 {
			next = next[:1]
		}
	}
	type kindRow struct {
		Kind  storecap.Kind `json:"kind"`
		Bytes int64         `json:"bytes"`
		Files int           `json:"files"`
	}
	kinds := []kindRow{}
	for _, u := range plan.Uses {
		kinds = append(kinds, kindRow{u.Kind, u.Bytes, u.Count})
	}
	limitText := l.desc
	if lerr != nil {
		limitText = lerr.Error()
	}
	if f.bools["json"] {
		return emit(stdout, map[string]any{"root": root, "limit_bytes": l.bytes, "limit": limitText, "default_limit": l.isDefault,
			"auto_clean": storeAutoPruneOn(gc), "used_bytes": plan.Size, "in_use_bytes": plan.InUse, "over": plan.Over(),
			"kinds": kinds, "next": next})
	}
	fmt.Fprintf(stdout, "store %s\n", root)
	for _, k := range kinds {
		fmt.Fprintf(stdout, "  %10s  %s (%d files)\n", humanBytes(k.Bytes), k.Kind, k.Files)
	}
	if lerr != nil {
		fmt.Fprintf(stdout, "counted %s — %s; nothing is cleaned until it is fixed\n", humanBytes(plan.Size), lerr)
	} else {
		fmt.Fprintf(stdout, "counted %s of a %s limit (%s)\n", humanBytes(plan.Size), humanBytes(l.bytes), l.desc)
	}
	if plan.InUse > 0 {
		fmt.Fprintf(stdout, "  plus %s of tools and caches in use just now, not counted\n", humanBytes(plan.InUse))
	}
	auto := "on"
	if !storeAutoPruneOn(gc) {
		auto = "off"
	}
	fmt.Fprintf(stdout, "automatic cleaning: %s\n", auto)
	head := "next to go if it goes over"
	if plan.Over() {
		head = "over the limit, would delete"
	}
	if len(next) == 0 {
		fmt.Fprintf(stdout, "%s: nothing is eligible\n", head)
	}
	for _, g := range next {
		fmt.Fprintf(stdout, "%s: %d %s, %s\n", head, g.Count, g.Kind, humanBytes(g.Bytes))
	}
	fmt.Fprintln(stdout, "change the limit: ctx-optimize config store-max 5% | 2GB · delete now: ctx-optimize store prune [--yes]")
	fmt.Fprintln(stdout, "other store commands: store delete [--path DIR] [--yes] | store gc [--yes] | store prune [--yes]")
	return nil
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
	gc, err := store.LoadGlobalConfig(root)
	if err != nil {
		return err
	}
	l, err := storeLimit(root, gc)
	if err != nil {
		return err
	}
	release, ok := storecap.Lock(root)
	if !ok {
		return fmt.Errorf("another prune is running (lock %s) — try again in a minute", filepath.Join(root, storecap.LockName))
	}
	defer release()
	plan, err := storecap.MakePlan(capInput(root, gc, l.bytes, f))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "store %s: %s in use, cap %s (%s)\n", root, humanBytes(plan.Size), humanBytes(plan.CapBytes), l.desc)
	if !plan.Over() {
		storecap.RecordCheck(root, plan.Size, plan.CapBytes, time.Now())
		fmt.Fprintln(stdout, "under the cap — nothing to delete")
		return nil
	}
	if len(plan.Items) == 0 {
		fmt.Fprintln(stdout, "over the cap, but nothing is eligible: what is left is protected (this repo's store, settings, logs, grammars) or was used in the last 10 minutes")
		return nil
	}
	if !f.bools["yes"] {
		printCapPlan(stdout, plan, "would delete")
		fmt.Fprintf(stdout, "after that: ~%s (cap %s)\n", humanBytes(plan.After), humanBytes(plan.CapBytes))
		if plan.StillOver {
			fmt.Fprintln(stdout, "still over the cap after everything eligible: raise it with config store-max, or remove stores by hand (store delete)")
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
	fmt.Fprintf(stdout, "now %s in use (cap %s)\n", humanBytes(plan.Size-res.Freed), humanBytes(plan.CapBytes))
	storecap.RecordCheck(root, plan.Size-res.Freed, plan.CapBytes, time.Now())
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

// autoStoreCap is the automatic path, run after a successful up|add|sync and at
// session start. It never walks the disk itself: at most once an hour it starts
// a detached copy of this program (`__clean`) and returns. It never runs in
// a per-tool hook or on a lookup.
func autoStoreCap(args []string, stdout io.Writer) {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	if st, serr := os.Stat(root); serr != nil || !st.IsDir() {
		return
	}
	gc, err := store.LoadGlobalConfig(root)
	if err != nil || !storeAutoPruneOn(gc) {
		return // unreadable settings may hold a limit: never guess
	}
	l, err := storeLimit(root, gc)
	if err != nil {
		fmt.Fprintf(stdout, "ctx-optimize: %v — nothing is cleaned until it is fixed\n", err)
		return
	}
	showStoreNotice(root, l, stdout)
	if !storecap.Due(root, l.bytes, time.Now()) {
		return
	}
	storecap.RecordCheck(root, 0, l.bytes, time.Now()) // one start an hour
	dir := ""
	if sc, err := resolveScope(f); err == nil {
		dir = sc.dir
	}
	spawnCleaner(root, dir, stdout)
}

// showStoreNotice prints a waiting "you are over the new default" message and
// records that it was said; cleaning may start an hour after that.
func showStoreNotice(root string, l storeLimitValue, stdout io.Writer) {
	pending := filepath.Join(root, storecap.NoticeName)
	b, err := os.ReadFile(pending)
	if err != nil {
		return
	}
	if !l.isDefault { // they chose a limit since: nothing to say
		os.Remove(pending)
		return
	}
	shown := filepath.Join(root, storecap.NoticedName)
	if os.Rename(pending, shown) != nil {
		return
	}
	now := time.Now()
	os.Chtimes(shown, now, now)
	fmt.Fprint(stdout, string(b))
}

// spawnCleaner is a seam: tests replace it so they never start a real process.
var spawnCleaner = spawnCleanerReal

func spawnCleanerReal(root, dir string, _ io.Writer) {
	if flag.Lookup("test.v") != nil {
		return // a test binary must never start itself again
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	a := []string{"__clean", "--store", root}
	if dir != "" {
		a = append(a, "--path", dir)
	}
	cmd := exec.Command(exe, a...)
	cmd.Dir = root                                    // never hold the repo directory open
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil // the caller's pipes must close when it exits
	cmd.SysProcAttr = detachedSysProcAttr()
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

// cmdStoreClean is the hidden `__clean` verb, what the detached copy runs: one automatic
// check, then exit. A user over the DEFAULT limit is told first and nothing is
// deleted until an hour after they were told.
func cmdStoreClean(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	if st, serr := os.Stat(root); serr != nil || !st.IsDir() {
		return nil
	}
	gc, err := store.LoadGlobalConfig(root)
	if err != nil || !storeAutoPruneOn(gc) {
		return nil
	}
	l, err := storeLimit(root, gc)
	if err != nil {
		return err
	}
	release, ok := storecap.Lock(root)
	if !ok {
		return nil // another process is cleaning
	}
	defer release()
	plan, err := storecap.MakePlan(capInput(root, gc, l.bytes, f))
	if err != nil {
		return err
	}
	pending := filepath.Join(root, storecap.NoticeName)
	if !plan.Over() || len(plan.Items) == 0 {
		os.Remove(pending)
		return nil
	}
	if l.isDefault {
		told, err := os.Stat(filepath.Join(root, storecap.NoticedName))
		if err != nil {
			return os.WriteFile(pending, []byte(overNotice(plan)), 0o600)
		}
		if time.Since(told.ModTime()) < storecap.RecheckEvery {
			return nil
		}
	}
	fmt.Fprintf(stdout, "store is %s, over its %s cap — pruning (turn off: ctx-optimize config store-auto-prune off)\n", humanBytes(plan.Size), humanBytes(plan.CapBytes))
	res, err := storecap.Apply(plan, "store.prune.auto", time.Now())
	if err != nil {
		return err
	}
	printApplied(stdout, res)
	if left := plan.Size - res.Freed; left > plan.CapBytes {
		fmt.Fprintf(stdout, "still %s: what is left is protected or recent — ctx-optimize store lists it\n", humanBytes(left))
	}
	return nil
}

func overNotice(p *storecap.Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "ctx-optimize: it keeps %s on disk, over the new default limit of %s. Nothing was deleted. It would delete:\n", humanBytes(p.Size), humanBytes(p.CapBytes))
	for _, g := range groupItems(p.Items) {
		fmt.Fprintf(&b, "  %d %s, %s\n", g.Count, g.Kind, humanBytes(g.Bytes))
	}
	b.WriteString("Cleaning starts in an hour. To keep more: ctx-optimize config store-max 10GB (or a percentage). To stop: ctx-optimize config store-auto-prune off. Details: ctx-optimize store\n")
	return b.String()
}
