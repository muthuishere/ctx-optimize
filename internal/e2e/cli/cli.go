// Package cli is the generic command line of the engine: hosts, scenarios, run, matrix. A project
// supplies its scenarios (an fs.FS of e2e.scenario/v1 files) and its setup hooks through Extra.
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/run"
)

// Extra is what a project plugs in.
type Extra struct {
	Name      string // program name for messages
	Scenarios fs.FS  // e2e.scenario/v1 *.json files at the top level
	Contracts fs.FS  // e2e.contract/v1 *.json files at the top level (replay-contract fallback)
	Registry  *run.Registry
	// Configure is called with the flags the project asked for before a run (e.g. a binary path).
	Flags func(fs *flag.FlagSet) func() error
}

const usage = `%[1]s - run a REAL coding-agent CLI against a local fake model and assert on what it did

  %[1]s hosts [--json] [--verbose]             capability matrix of every host on this machine (nothing is claimed that no run proved)
  %[1]s scenarios                              list the scenarios
  %[1]s run [flags] [scenario...]              run scenarios (all when none named)
      --host a,b          hosts (default: every verified, installed host)
      --mode script|replay|record   traffic mode (default script)
      --tapes DIR         replay reads / record writes <scenario>.<host>.jsonl
      --faults 429@1      override the scenario's fault plan
      --timeout 90s       hard timeout per host process (default: the scenario's timeout_sec, else 90s; the process group is killed)
      --keep              keep the isolated temp root (printed in the result)
      --loose             replay: do not compare tool-result text with the tape
      --no-egress-guard   do not point the host at the deny-all CONNECT proxy
      --json [--requests] machine-readable result (--requests adds the request log)
      --scenario-file F   run one extra scenario file
      --trace-dir DIR     trace every run: <scenario>.<host>.trace.jsonl (e2e.trace/v1) + .timeline.txt + .tree.txt
  %[1]s contract [--json] [name...]            replay-contract fallback: pipe a recorded hook payload into the command under test, assert its output (no host launched)
  %[1]s tape check FILE                        validate a tape (schema, no credential-shaped text)
  %[1]s trace show|tree FILE                   a trace as a timeline or as its agent/tool span tree
  %[1]s trace coverage [--unsupported host=why]... FILE...   per-host coverage matrix (observed / inferred / unsupported)
  %[1]s version

Real-host runs belong in the klark session ctx-optimize0test; go test never launches a real host.
Exit: 0 all selected passed or skipped, 1 a run failed, 2 usage.
`

// Run is the entry point: args exclude the program name.
func Run(args []string, stdout, stderr io.Writer, x Extra) int {
	if x.Name == "" {
		x.Name = "e2e"
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintf(stdout, usage, x.Name)
		return 0
	}
	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, x.Name, "e2e.tape/v1 e2e.scenario/v1")
		return 0
	case "hosts":
		return cmdHosts(args[1:], stdout, stderr)
	case "scenarios":
		return cmdScenarios(stdout, stderr, x)
	case "run":
		return cmdRun(args[1:], stdout, stderr, x)
	case "tape":
		return cmdTape(args[1:], stdout, stderr)
	case "contract":
		return cmdContract(args[1:], stdout, stderr, x)
	case "trace":
		return cmdTrace(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "%s: unknown command %q\n\n", x.Name, args[0])
	fmt.Fprintf(stderr, usage, x.Name)
	return 2
}

func cmdHosts(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("hosts", flag.ContinueOnError)
	fl.SetOutput(stderr)
	asJSON := fl.Bool("json", false, "")
	verbose := fl.Bool("verbose", false, "")
	if fl.Parse(args) != nil {
		return 2
	}
	var caps []host.Capability
	for _, a := range host.All() {
		caps = append(caps, a.Detect(context.Background()))
	}
	if *asJSON {
		b, _ := json.MarshalIndent(caps, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "HOST\tVERSION\tSTATUS\tWIRE\tHOW IT IS POINTED AT THE FAKE MODEL")
	for _, c := range caps {
		v := c.Version
		if !c.Installed {
			v = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", c.Name, v, c.Status, c.Wire, c.BaseURL)
	}
	tw.Flush()
	if *verbose {
		for _, c := range caps {
			fmt.Fprintf(stdout, "\n%s: %s\n  headless: %s\n", c.Name, c.Reason, c.Headless)
			if len(c.Flags) > 0 {
				fmt.Fprintf(stdout, "  capability words in --help: %s\n", strings.Join(c.Flags, ", "))
			}
		}
	}
	return 0
}

func loadScenarios(x Extra) ([]run.Scenario, error) {
	if x.Scenarios == nil {
		return nil, nil
	}
	return run.LoadAll(x.Scenarios)
}

func cmdScenarios(stdout, stderr io.Writer, x Extra) int {
	ss, err := loadScenarios(x)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, s := range ss {
		hosts := "all verified hosts"
		if len(s.Hosts) > 0 {
			hosts = strings.Join(s.Hosts, ",")
		}
		fmt.Fprintf(stdout, "%-22s %s [%s]\n", s.Name, s.Description, hosts)
	}
	return 0
}

func cmdRun(args []string, stdout, stderr io.Writer, x Extra) int {
	fl := flag.NewFlagSet("run", flag.ContinueOnError)
	fl.SetOutput(stderr)
	hostsF := fl.String("host", "", "")
	mode := fl.String("mode", "script", "")
	tapes := fl.String("tapes", "", "")
	faults := fl.String("faults", "", "")
	timeout := fl.Duration("timeout", 0, "")
	keep := fl.Bool("keep", false, "")
	loose := fl.Bool("loose", false, "")
	noEgress := fl.Bool("no-egress-guard", false, "")
	asJSON := fl.Bool("json", false, "")
	withReq := fl.Bool("requests", false, "")
	file := fl.String("scenario-file", "", "")
	traceDir := fl.String("trace-dir", "", "")
	var post func() error
	if x.Flags != nil {
		post = x.Flags(fl)
	}
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if post != nil {
		if err := post(); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	ss, err := loadScenarios(x)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *file != "" {
		b, err := os.ReadFile(*file)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		s, err := run.Parse(b)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		ss = append(ss, s)
	}
	want := map[string]bool{}
	for _, n := range fl.Args() {
		want[n] = true
	}
	var sel []run.Scenario
	all := len(want) == 0
	for _, s := range ss {
		if all || want[s.Name] {
			sel = append(sel, s)
			delete(want, s.Name)
		}
	}
	if len(want) > 0 {
		var miss []string
		for n := range want {
			miss = append(miss, n)
		}
		sort.Strings(miss)
		fmt.Fprintf(stderr, "unknown scenario(s): %s\n", strings.Join(miss, ", "))
		return 2
	}
	switch run.Mode(*mode) {
	case run.Script, run.Replay, run.Record:
	default:
		fmt.Fprintf(stderr, "unknown --mode %q (script, replay, record)\n", *mode)
		return 2
	}
	var adapters []host.Adapter
	if *hostsF != "" {
		for _, n := range strings.Split(*hostsF, ",") {
			a, ok := host.ByName(strings.TrimSpace(n))
			if !ok {
				fmt.Fprintf(stderr, "unknown host %q (known: %s)\n", n, strings.Join(host.Names(), ", "))
				return 2
			}
			adapters = append(adapters, a)
		}
	} else {
		for _, a := range host.All() {
			if c := a.Detect(context.Background()); c.Status == host.Verified && c.Installed {
				adapters = append(adapters, a)
			}
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	opt := run.Options{Mode: run.Mode(*mode), TapeDir: *tapes, Timeout: *timeout, Keep: *keep, NoEgressGuard: *noEgress,
		LooseToolResults: *loose, FaultsOverride: *faults, Registry: x.Registry, TraceDir: *traceDir}
	var results []run.Result
	failed := false
	for _, s := range sel {
		for _, a := range adapters {
			if !s.AppliesTo(a.Name()) {
				continue
			}
			r := run.RunOne(ctx, s, a, opt)
			results = append(results, r)
			if !*asJSON {
				printResult(stdout, r)
			}
			if !r.Pass && r.Skipped == "" {
				failed = true
			}
		}
	}
	for _, w := range run.UnseenKnown(results) {
		fmt.Fprintln(stderr, w)
	}
	if *asJSON {
		fmt.Fprintln(stdout, string(run.JSON(results, *withReq)))
	} else {
		pass, fail, skip := 0, 0, 0
		for _, r := range results {
			switch {
			case r.Skipped != "":
				skip++
			case r.Pass:
				pass++
			default:
				fail++
			}
		}
		fmt.Fprintf(stdout, "\n%d passed, %d failed, %d skipped (%s mode)\n", pass, fail, skip, *mode)
	}
	if failed {
		return 1
	}
	return 0
}

func printResult(w io.Writer, r run.Result) {
	switch {
	case r.Skipped != "":
		fmt.Fprintf(w, "SKIP %-20s %-9s %s\n", r.Scenario, r.Host, r.Skipped)
	case r.Pass:
		note := ""
		if r.Note != "" {
			note = "  (" + r.Note + ")"
		}
		fmt.Fprintf(w, "PASS %-20s %-9s %-7s %dms, %d model calls%s\n", r.Scenario, r.Host, r.HostVersion, r.DurationMs, r.ModelCalls, note)
		if r.EgressSummary != "" {
			fmt.Fprintf(w, "       %s:\n", r.EgressSummary)
			for _, k := range r.EgressKnown {
				fmt.Fprintf(w, "         - %s\n", k)
			}
		}
		if r.Trace != nil && r.Trace.Path != "" {
			fmt.Fprintf(w, "       trace: %s (%d events from %s)\n", r.Trace.Path, r.Trace.Events, strings.Join(r.Trace.Sources, ","))
		}
	default:
		fmt.Fprintf(w, "FAIL %-20s %-9s %-7s %dms, %d model calls\n", r.Scenario, r.Host, r.HostVersion, r.DurationMs, r.ModelCalls)
		for _, f := range r.Failures {
			fmt.Fprintf(w, "       - %s\n", f)
		}
		if r.StderrTail != "" {
			fmt.Fprintf(w, "       host stderr: %s\n", strings.ReplaceAll(r.StderrTail, "\n", " | "))
		}
	}
}
