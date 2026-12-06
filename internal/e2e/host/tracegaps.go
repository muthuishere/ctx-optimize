package host

// TraceGapper is implemented by an adapter that knows, from measured runs, which trace
// categories no source on its host can show; the coverage matrix prints the reason instead of
// "not seen". Every entry is a measured fact (ctx-e2e runs, 2026-12-06), not a guess.
type TraceGapper interface{ TraceGaps() map[string]string }

func (Claude) TraceGaps() map[string]string {
	return map[string]string{
		"network": "with CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 it makes no non-model request",
	}
}

func (Codex) TraceGaps() map[string]string {
	return map[string]string{
		"cost":     "codex exec --json reports tokens, never a cost",
		"subagent": "codex exec 0.170.0 offers multi_agent_v1 but answers \"unsupported call\"",
	}
}

func (Copilot) TraceGaps() map[string]string {
	return map[string]string{
		"cost":    "copilot --output-format json prints no usage or cost",
		"network": "COPILOT_OFFLINE=true: no non-model request was made",
	}
}

func (OpenCode) TraceGaps() map[string]string {
	return map[string]string{
		"user.prompt": "opencode run --format json prints no prompt event and opencode has JS plugins, not command hooks",
		"hook.pre":    "opencode has JS plugins, not command hooks (not wired)",
		"hook.post":   "opencode has JS plugins, not command hooks (not wired)",
	}
}

func (Grok) TraceGaps() map[string]string {
	return map[string]string{"cost": "grok stream-json reports tokens, never a cost"}
}

func (Agy) TraceGaps() map[string]string {
	return map[string]string{
		"hook.pre":          "no command-hook system was found that agy 1.5.25 runs headless",
		"hook.post":         "no command-hook system was found that agy 1.5.25 runs headless",
		"assistant.message": "agy stream-json carries the final answer only in its result event",
		"cost":              "agy stream-json reports tokens, never a cost",
		"subagent":          "invoke_subagent needs a subagent the project defined; none is in the synthetic repo",
	}
}
