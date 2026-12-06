package cli

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
)

func readTrace(p string) (*trace.Trace, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return trace.ReadJSONL(f)
}

func cmdTrace(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "usage: trace show|tree FILE | trace coverage [--unsupported host=why]... FILE...")
		return 2
	}
	switch args[0] {
	case "show", "tree":
		t, err := readTrace(args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if args[0] == "show" {
			fmt.Fprint(stdout, t.Timeline())
		} else {
			fmt.Fprint(stdout, t.Tree())
		}
		return 0
	case "coverage":
		cols := map[string]*trace.Column{}
		var order []string
		col := func(h string) *trace.Column {
			if c := cols[h]; c != nil {
				return c
			}
			cols[h] = &trace.Column{Host: h}
			order = append(order, h)
			return cols[h]
		}
		rest := args[1:]
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			if a == "--unsupported" && i+1 < len(rest) {
				h, why, _ := strings.Cut(rest[i+1], "=")
				col(h).Unsupported = why
				i++
				continue
			}
			t, err := readTrace(a)
			if err != nil {
				fmt.Fprintf(stderr, "%s: %v\n", a, err)
				return 1
			}
			col(t.Header.Host).Merge(t)
		}
		var out []trace.Column
		for _, h := range order {
			c := *cols[h]
			if a, ok := host.ByName(h); ok {
				if g, ok := a.(host.TraceGapper); ok {
					c.NoSource = g.TraceGaps()
				}
			}
			out = append(out, c)
		}
		sort.SliceStable(out, func(i, j int) bool { return (out[i].Unsupported == "") && (out[j].Unsupported != "") })
		fmt.Fprint(stdout, trace.Matrix(out))
		for _, c := range out {
			if c.Unsupported != "" {
				fmt.Fprintf(stdout, "\n%s: unsupported: %s\n", c.Host, c.Unsupported)
			}
		}
		return 0
	}
	fmt.Fprintf(stderr, "unknown trace command %q\n", args[0])
	return 2
}
