package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/project"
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
		note := r.Source
		if r.Key != k {
			note = "all, " + r.Source
		}
		if r.Source == "default" {
			fmt.Fprintf(w, "%s = %s\n", k, v)
		} else {
			fmt.Fprintf(w, "%s = %s  (%s)\n", k, v, note)
		}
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
	}
	return &gc.All
}

// configSwitch is `config <switch-key> [on|off] [--project]`.
func configSwitch(f *flags, storeRoot string, gc *store.GlobalConfig, sc *scope, pc *project.Config, toProject bool, stdout io.Writer) error {
	key := f.args[0]
	if len(f.args) == 1 {
		r := switches.Load(storeRoot, sc.rootDir).Effective(key)
		if r.On {
			fmt.Fprintln(stdout, "on")
		} else {
			fmt.Fprintln(stdout, "off")
		}
		return nil
	}
	v, err := switches.Normalize(f.args[1])
	if err != nil {
		return err
	}
	if toProject {
		file := filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName))
		before := audit.FileHash(file)
		*switchField(gc, pc, key, true) = v
		if err := project.Save(sc.rootDir, pc); err != nil {
			return err
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + key + "=" + v, Target: file,
			BeforeHash: before, AfterHash: audit.FileHash(file)})
		fmt.Fprintf(stdout, "%s = %s  (project: %s — commit it)\n", key, v, file)
		return nil
	}
	file := filepath.Join(storeRoot, "config.json")
	before := audit.FileHash(file)
	*switchField(gc, pc, key, false) = v
	if err := store.SaveGlobalConfig(storeRoot, gc); err != nil {
		return err
	}
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + key + "=" + v, Target: file,
		BeforeHash: before, AfterHash: audit.FileHash(file)})
	fmt.Fprintf(stdout, "%s = %s\n", key, v)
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
	rec := newHookRec(args, host, session, label, cmd)
	rec.ev.Reason = "disabled"
	rec.flush()
}

// hookSwitchOn answers, for a hook, whether feature key is on from cwd. Two
// small JSON reads, no process. A store root that cannot be resolved never
// disables anything.
func hookSwitchOn(args []string, key, cwd string) bool {
	root, err := store.Root(parseFlags(args).strs["store"])
	if err != nil {
		return true
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	return switches.Enabled(root, cwd, key)
}
