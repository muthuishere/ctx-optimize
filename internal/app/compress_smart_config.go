package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/store"
)

// configSmart reads or sets compress.smart.{test_run,diagnostics,listing,collapse}
// (ADR 51): true = on (default), false = off.
func configSmart(args []string, g *store.GlobalConfig, storeRoot string, stdout io.Writer) error {
	if g.Compress == nil {
		g.Compress = &store.CompressConfig{}
	}
	if g.Compress.Smart == nil {
		g.Compress.Smart = &store.CompressSmart{}
	}
	s := g.Compress.Smart
	fields := map[string]**bool{
		"compress.smart.test_run": &s.TestRun, "compress.smart.diagnostics": &s.Diagnostics,
		"compress.smart.listing": &s.Listing, "compress.smart.collapse": &s.Collapse,
	}
	p, ok := fields[args[0]]
	if !ok {
		return fmt.Errorf("unknown config key %q — smart keys: compress.smart.test_run, compress.smart.diagnostics, compress.smart.listing, compress.smart.collapse", args[0])
	}
	if len(args) == 1 {
		v := true
		if *p != nil {
			v = **p
		}
		fmt.Fprintln(stdout, v)
		return nil
	}
	var v bool
	switch strings.ToLower(args[1]) {
	case "true", "on", "1":
		v = true
	case "false", "off", "0":
		v = false
	default:
		return fmt.Errorf("%s must be true or false", args[0])
	}
	*p = &v
	if err := store.SaveGlobalConfig(storeRoot, g); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s = %t\n", args[0], v)
	return nil
}
