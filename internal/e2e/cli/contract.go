package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/muthuishere/ctx-optimize/internal/e2e/run"
)

func cmdContract(args []string, stdout, stderr io.Writer, x Extra) int {
	fl := flag.NewFlagSet("contract", flag.ContinueOnError)
	fl.SetOutput(stderr)
	asJSON := fl.Bool("json", false, "")
	var post func() error
	if x.Flags != nil {
		post = x.Flags(fl)
	}
	if fl.Parse(args) != nil {
		return 2
	}
	if post != nil {
		if err := post(); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	if x.Contracts == nil {
		fmt.Fprintln(stderr, "no contracts registered")
		return 2
	}
	cs, err := run.LoadContracts(x.Contracts)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	want := map[string]bool{}
	for _, n := range fl.Args() {
		want[n] = true
	}
	var rs []run.ContractResult
	failed := false
	for _, c := range cs {
		if len(want) > 0 && !want[c.Name] {
			continue
		}
		r := run.RunContract(context.Background(), c, run.Options{Registry: x.Registry})
		rs = append(rs, r)
		if !r.Pass {
			failed = true
		}
		if !*asJSON {
			status := "PASS"
			if !r.Pass {
				status = "FAIL"
			}
			note := ""
			if r.Note != "" {
				note = "  (" + r.Note + ")"
			}
			fmt.Fprintf(stdout, "%s %-28s %-8s %-12s %s%s\n", status, r.Contract, r.Host, r.HostVersion, r.Event, note)
			for _, f := range r.Failures {
				fmt.Fprintf(stdout, "       - %s\n", f)
			}
		}
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rs, "", "  ")
		fmt.Fprintln(stdout, string(b))
	}
	if failed {
		return 1
	}
	return 0
}
