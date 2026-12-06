package app

import (
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/scan"
)

// declaresCommands reports whether the repo's own config makes up/add run something:
// a remote.pull, an adapter (declared or dropped into .ctxoptimize/adapters/) or a native
// source, at the root OR in any configured module (a monorepo module's dropped adapter runs
// on up too). Agent-facing hints use it to avoid telling an agent to run those commands; the
// user decides (ADR 2026-12-06-config-scope, decision 10).
func declaresCommands(dir string) bool { return declaresIn(dir, map[string]bool{}) }

func declaresIn(dir string, seen map[string]bool) bool {
	abs, err := filepath.Abs(dir)
	if err != nil || seen[abs] {
		return false
	}
	seen[abs] = true
	pc, err := project.Load(abs)
	if err != nil || pc == nil {
		return false
	}
	if pc.RemoteCommand("pull") != "" || len(pc.Sources) > 0 {
		return true
	}
	if ads, aerr := project.AllAdapters(abs); aerr == nil && len(ads) > 0 {
		return true
	}
	if len(pc.Modules) == 0 {
		return false
	}
	mods, err := scan.Expand(abs, pc.Modules)
	if err != nil {
		return false
	}
	for _, m := range mods {
		for _, p := range m.Dirs() {
			if declaresIn(filepath.Join(abs, filepath.FromSlash(p)), seen) {
				return true
			}
		}
	}
	return false
}
