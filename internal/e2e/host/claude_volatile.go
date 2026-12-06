package host

import "regexp"

// Volatile: Claude Code's async Agent tool result names a random agent id ("agentId: <hex>",
// "to: '<hex>'", "tasks/<hex>.output") and the run's root as a project slug
// ("-private-var-...-ctxe2e-<n>-proj"), whose length varies with the temp name.
func (Claude) Volatile() []*regexp.Regexp {
	return []*regexp.Regexp{
		regexp.MustCompile(`(agentId: |to: ')[0-9a-f]{8,}`),
		regexp.MustCompile(`tasks/[0-9a-f]{8,}\.output`),
		regexp.MustCompile(`[A-Za-z0-9_-]*ctxe2e-[0-9]+(-proj)?`),
	}
}
