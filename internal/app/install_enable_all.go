package app

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// `install --enable-all` is install plus every optional part: compression, helper
// agents and the large-read gate (ADR 2026-12-24-install-enable-all). It runs the
// code behind `config input-compress on`, `config output-delegate on` and
// `config shunt on`. external-worker and audit stay as they are.

const enableAllFlag = "enable-all"

// Which agents each part supports; the others get a "not supported" line.
var (
	compressHosts = []string{"claude", "devin", "opencode", "copilot", "agy", "karya"}
	gateHosts     = []string{"claude", "devin", "opencode", "agy"}
)

// installEnableAll handles the flag; handled is false for a plain install.
func installEnableAll(f *flags, args []string, stdout io.Writer) (handled bool, err error) {
	for _, name := range []string{enableAllFlag, "dry-run"} {
		if v, ok := f.strs[name]; ok {
			return true, fmt.Errorf("--%s takes no value (got %q); name an agent with --claude, --devin, ...", name, v)
		}
	}
	dry := f.bools["dry-run"]
	if !f.bools[enableAllFlag] {
		if dry { // never write on a flag that asks for a preview
			return true, fmt.Errorf("install --dry-run works only with --%s", enableAllFlag)
		}
		return false, nil
	}
	for _, name := range []string{"skills", "hooks"} {
		if f.bools[name] {
			return true, fmt.Errorf("--%s installs one part and --%s installs everything: use one of them", name, enableAllFlag)
		}
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return true, err
	}
	sc, err := resolveScope(f)
	if err != nil {
		return true, err
	}

	plats := installPlatforms(f)
	named := false
	for _, p := range plats {
		named = named || f.bools[p]
	}
	if !named && skills.AgyFound() { // a plain install leaves AGY to its own flag
		plats = append(plats, "agy")
	}
	run := *f
	run.args = nil
	run.keepAdvisor = true
	if named {
		run.only = map[string]bool{}
		for _, p := range plats {
			run.only[p] = true
		}
	}

	var failed []string
	step := func(title string, do func(w io.Writer) error) {
		fmt.Fprintf(stdout, "\n== %s ==\n", title)
		var out bytes.Buffer
		err := do(io.MultiWriter(stdout, &out))
		if err != nil {
			fmt.Fprintf(stdout, "failed: %v\n", err)
		}
		if err != nil || hookWriteFailed(out.String()) {
			failed = append(failed, title)
		}
	}
	// supported narrows plats to a part's agents and names the ones left out.
	supported := func(w io.Writer, hosts []string) []string {
		var yes []string
		for _, p := range plats {
			if slices.Contains(hosts, p) {
				yes = append(yes, p)
			} else {
				fmt.Fprintf(w, "%-8s not supported\n", shownHosts([]string{p})[0])
			}
		}
		return yes
	}
	turnOn := func(w io.Writer, key string) error {
		st := switches.Load(storeRoot, sc.rootDir)
		if st.Global.Get(key) == "on" {
			fmt.Fprintf(w, "%s already on\n", switches.Display(key))
			if why := st.Unreachable(key, true); why != "" {
				fmt.Fprintf(w, "note: %s\n", why)
			}
			return nil
		}
		if dry {
			fmt.Fprintf(w, "would turn on %s\n", switches.Display(key))
			return nil
		}
		gc, err := store.LoadGlobalConfig(storeRoot)
		if err != nil {
			return err
		}
		g := run
		g.args = []string{key, "on"}
		return configSwitch(&g, storeRoot, gc, sc, nil, false, w)
	}

	step("skill and hook", func(w io.Writer) error {
		if dry {
			fmt.Fprintf(w, "would install for: %s\n", strings.Join(shownHosts(plats), ", "))
			return nil
		}
		return installSurfaces(&run, plats, w)
	})
	step("compression (text and images)", func(w io.Writer) error {
		hosts := supported(w, compressHosts)
		if len(hosts) == 0 {
			return nil
		}
		for _, key := range []string{switches.InputCompression, switches.ImageCompression} {
			if err := turnOn(w, key); err != nil {
				return err
			}
		}
		if dry {
			fmt.Fprintf(w, "would add the hooks for: %s\n", strings.Join(shownHosts(hosts), ", "))
			return nil
		}
		return ensureCompressionHooks(&run, storeRoot, w)
	})
	step("helper agents", func(w io.Writer) error {
		g := &flags{strs: map[string]string{}, bools: map[string]bool{"dry-run": dry}, args: []string{outputDelegateWord, "on"}, keepAdvisor: true}
		if named {
			hosts := supported(w, outputDelegateHosts)
			if len(hosts) == 0 {
				return nil
			}
			for _, h := range hosts {
				g.bools[h] = true
			}
		}
		return configOutputDelegate(g, storeRoot, w)
	})
	step("large-read gate", func(w io.Writer) error {
		hosts := supported(w, gateHosts)
		if len(hosts) == 0 {
			return nil
		}
		if err := turnOn(w, switches.Shunt); err != nil {
			return err
		}
		if dry {
			fmt.Fprintf(w, "would add the hooks for: %s\n", strings.Join(shownHosts(hosts), ", "))
			return nil
		}
		return afterShuntMode(&run, "compress.shunt_mode", "route", storeRoot, false, w)
	})

	fmt.Fprintln(stdout)
	if named {
		fmt.Fprintln(stdout, "compression and the gate are machine-wide switches: they also apply to any other agent that already has our hooks")
	}
	if len(failed) > 0 {
		return true, fmt.Errorf("install --%s: failed: %s", enableAllFlag, strings.Join(failed, ", "))
	}
	if dry {
		fmt.Fprintln(stdout, "dry run: nothing was written")
	} else {
		fmt.Fprintln(stdout, "done. Restart your agent to load the new hooks and helpers.")
	}
	return true, nil
}

// hookWriteFailed finds a hook that could not be written: the installers print
// that and carry on. "skipped (config hooks = ...)" is the user's own setting.
func hookWriteFailed(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "skipped (config ") {
			continue
		}
		if strings.Contains(line, ": skipped (") || strings.Contains(line, " hook  skipped (") || strings.Contains(line, "no gate: ") ||
			strings.Contains(line, "hooks skipped (") {
			return true
		}
	}
	return false
}

func shownHosts(plats []string) []string {
	out := make([]string, len(plats))
	for i, p := range plats {
		if out[i] = p; p == "karya" {
			out[i] = "host"
		}
	}
	return out
}
