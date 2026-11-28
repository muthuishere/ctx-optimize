package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// GlobalConfig is the machine-level config at <store root>/config.json —
// settings that belong to the user's setup, not to any one repo. Repos keep
// their own committed .ctxoptimize/config.json; this file is never committed
// anywhere. Keys are flat artifact nouns; values name who gets the artifact.
type GlobalConfig struct {
	// Instructions picks which agent-instruction files `init` writes the
	// pointer block into: CLAUDE, AGENTS, ALL (default), or NONE.
	Instructions string `json:"instructions,omitempty"`
	// Skills picks which skill dirs `install --skills` writes:
	// CLAUDE (~/.claude/skills), AGENTS (~/.agents/skills), or ALL (default).
	Skills string `json:"skills,omitempty"`
	// Hooks picks which platforms' prompt-hook files `install` writes:
	// CLAUDE, AGENTS (codex+copilot), ALL (default), or NONE. Devin needs no
	// hook file — it reads the Claude hook and AGENTS.md natively.
	Hooks string `json:"hooks,omitempty"`
	// Autosync is the machine-wide default for lazy code re-sync on a read verb
	// (ADR 2026-07-24-lazy-autosync, lever 3): off (default) | lazy | block
	// (accepts a bool too — see AutosyncMode). A repo's committed
	// .ctxoptimize/config.json overrides this; CTX_OPTIMIZE_AUTOSYNC overrides
	// both.
	Autosync AutosyncMode `json:"autosync,omitempty"`
	// Compress tunes `compress` (ADR 2026-11-26-recoverable-compression); the
	// zero value means the built-in defaults.
	Compress *CompressConfig `json:"compress,omitempty"`

	// On/off switches (ADR 2026-11-29-config-switches): "on" | "off", absent =
	// on. all=off wins over the three feature keys.
	InputCompression string `json:"input_compression,omitempty"`
	ImageCompression string `json:"image_compression,omitempty"`
	OutputDelegation string `json:"output_delegation,omitempty"`
	All              string `json:"all,omitempty"`

	// Legacy v0.2.6 shape ({"agents":{"type":...}}) — read-only alias,
	// never written back.
	LegacyAgents *struct {
		Type string `json:"type,omitempty"`
	} `json:"agents,omitempty"`
}

func globalConfigPath(root string) string { return filepath.Join(root, "config.json") }

// LoadGlobalConfig reads <root>/config.json; absent → zero config, not an
// error (defaults apply).
func LoadGlobalConfig(root string) (*GlobalConfig, error) {
	data, err := os.ReadFile(globalConfigPath(root))
	if os.IsNotExist(err) {
		return &GlobalConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c GlobalConfig
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if c.Instructions == "" && c.LegacyAgents != nil {
		c.Instructions = c.LegacyAgents.Type
	}
	c.LegacyAgents = nil
	return &c, nil
}

// SaveGlobalConfig writes the config pretty-printed (git-diffable house
// style, even though this file lives outside any repo).
func SaveGlobalConfig(root string, c *GlobalConfig) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	c.LegacyAgents = nil
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(globalConfigPath(root), append(data, '\n'), 0o644)
}

// CompressConfig is the machine-wide tuning of deterministic output
// compression. Every field is optional; 0 means the default.
type CompressConfig struct {
	Lines        int            `json:"lines,omitempty"`          // outputs up to this many lines pass through (default 25)
	Bytes        int            `json:"bytes,omitempty"`          // ...unless longer than this many bytes (default 8192)
	LineBytes    int            `json:"line_bytes,omitempty"`     // a preview line longer than this is clipped (default 400)
	MaxLines     int            `json:"max_lines,omitempty"`      // preview budget in lines (default 100, ADR 53)
	KeepDays     int            `json:"keep_days,omitempty"`      // artifacts older than this are removed on write (default 7)
	ImageMaxEdge int            `json:"image_max_edge,omitempty"` // an image the agent reads is shrunk to this long edge (default 1024, ADR 55)
	MaxStoreMB   int            `json:"max_store_mb,omitempty"`   // artifact directory cap, oldest removed first (default 1024, ADR 54)
	Smart        *CompressSmart `json:"smart,omitempty"`          // smart preview opt-outs (ADR 51); absent or true = on
}

// CompressSmart switches smart preview shapes off (false). Nil means on.
type CompressSmart struct {
	TestRun     *bool `json:"test_run,omitempty"`
	Diagnostics *bool `json:"diagnostics,omitempty"`
	Listing     *bool `json:"listing,omitempty"`
	Collapse    *bool `json:"collapse,omitempty"`
}
