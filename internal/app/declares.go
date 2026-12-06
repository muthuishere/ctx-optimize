package app

import "github.com/muthuishere/ctx-optimize/internal/project"

// declaresCommands reports whether the repo's own config makes up/add run something:
// a remote.pull, an adapter (declared or dropped into .ctxoptimize/adapters/) or a native
// source. Agent-facing hints use it to avoid telling an agent to run those commands; the
// user decides (ADR 2026-12-06-config-scope, decision 10).
func declaresCommands(dir string) bool {
	pc, err := project.Load(dir)
	if err != nil || pc == nil {
		return false
	}
	if pc.RemoteCommand("pull") != "" || len(pc.Sources) > 0 {
		return true
	}
	ads, err := project.AllAdapters(dir)
	return err == nil && len(ads) > 0
}
