package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// autosyncEffective folds env > project > global > off, naming the winner.
func autosyncEffective(gc *store.GlobalConfig, pc *project.Config) (store.AutosyncMode, string) {
	if v := os.Getenv(autosyncEnv); v != "" {
		return store.ParseAutosync(v), "env " + autosyncEnv
	}
	if pc != nil && pc.Autosync != "" {
		return pc.Autosync, "project"
	}
	if gc != nil && gc.Autosync != "" {
		return gc.Autosync, "global"
	}
	return store.AutosyncOff, "default"
}

func wikiEffective(pc *project.Config) (string, string) {
	if pc != nil && pc.Wiki != nil {
		return onOffWord(*pc.Wiki), "project"
	}
	return "off", "default"
}

// printScopeKeys is the bare-listing tail for the keys that live outside the switch table.
func printScopeKeys(w io.Writer, gc *store.GlobalConfig, pc *project.Config) {
	am, src := autosyncEffective(gc, pc)
	fmt.Fprintf(w, "autosync = %s%s\n", am, srcSuffix(src))
	wv, wsrc := wikiEffective(pc)
	fmt.Fprintf(w, "wiki = %s%s\n", wv, srcSuffix(wsrc))
}

func srcSuffix(src string) string {
	if src == "default" {
		return ""
	}
	return "  (" + src + ")"
}

// configScopeKey is `config autosync|wiki [value] [--project|--global]` (ADR
// 2026-12-06-config-scope, 12). autosync: off|lazy|block|unset, global default
// with a per-repo override. wiki: per-repo only (the repo decides whether it
// wants a per-file wiki), on|off|unset.
func configScopeKey(f *flags, storeRoot string, gc *store.GlobalConfig, sc *scope, pc *project.Config, toProject bool, stdout io.Writer) error {
	key := f.args[0]
	if len(f.args) == 1 {
		switch key {
		case "autosync":
			if f.bools["project"] || f.bools["global"] {
				m := string(gc.Autosync)
				if f.bools["project"] {
					m = string(pc.Autosync)
				}
				if m == "" {
					m = "unset"
				}
				fmt.Fprintln(stdout, m)
				return nil
			}
			m, src := autosyncEffective(gc, pc)
			fmt.Fprintln(stdout, m)
			fmt.Fprintf(stderrW, "source: %s\n", src)
		default:
			v, src := wikiEffective(pc)
			fmt.Fprintln(stdout, v)
			fmt.Fprintf(stderrW, "source: %s\n", src)
		}
		return nil
	}
	val := strings.ToLower(strings.TrimSpace(f.args[1]))
	unset := val == "unset" || val == "inherit"
	var file string
	var before string
	save := func() error { return nil }
	if toProject {
		file = filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName))
		save = func() error { return project.Save(sc.rootDir, pc) }
	} else {
		file = filepath.Join(storeRoot, "config.json")
		save = func() error { return store.SaveGlobalConfig(storeRoot, gc) }
	}
	before = audit.FileHash(file)
	switch key {
	case "autosync":
		if !unset && val != "off" && val != "lazy" && val != "block" {
			return fmt.Errorf("autosync takes off, lazy, block or unset (got %q)", f.args[1])
		}
		m := store.AutosyncMode(val)
		if unset {
			m = ""
		}
		if toProject {
			pc.Autosync = m
		} else {
			gc.Autosync = m
		}
	case "wiki":
		if !toProject {
			return fmt.Errorf("wiki is a per-repo setting (the repo decides whether it wants a per-file wiki): add --project")
		}
		switch {
		case unset:
			pc.Wiki = nil
		case val == "on" || val == "off":
			b := val == "on"
			pc.Wiki = &b
		default:
			return fmt.Errorf("wiki takes on, off or unset (got %q)", f.args[1])
		}
	}
	if err := save(); err != nil {
		return err
	}
	shown := val
	if unset {
		shown = "unset (inherits)"
	}
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.set " + key + "=" + shown, Target: file,
		BeforeHash: before, AfterHash: audit.FileHash(file)})
	if toProject {
		fmt.Fprintf(stdout, "%s = %s  (project: %s — commit it)\n", key, shown, file)
	} else {
		fmt.Fprintf(stdout, "%s = %s\n", key, shown)
	}
	return nil
}

// isStringTuning: is this dotted key a string setting (image-mode, shunt-mode, ...)?
func isStringTuning(dotted string) bool {
	var c store.CompressConfig
	return imageStringField(&c, dotted) != nil || dotted == "compress.shunt_mode"
}

// tuningWordForDotted maps compress.lines -> "lines" (the table's word), "" if none.
func tuningWordForDotted(dotted string) string {
	for _, k := range tuningKeys {
		if k.dotted == dotted {
			return k.word
		}
	}
	return ""
}
