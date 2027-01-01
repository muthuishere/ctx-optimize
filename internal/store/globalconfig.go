package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	// CompressAudit is the measurement switch (ADR 2026-11-30): "on" makes the
	// hooks write compress.ndjson rows; absent = off. Not the mutation log.
	CompressAudit string `json:"compress_audit,omitempty"`
	// GraphInjection ("on"|"off", absent = on) gates the user-prompt and
	// session-start hooks that print the graph pointer (ADR 2026-12-06-config-scope).
	GraphInjection string `json:"graph_injection,omitempty"`
	All            string `json:"all,omitempty"`

	// StoreMaxMB caps the WHOLE store root (ADR 2026-11-30-audit-switch-store-cap),
	// in MB; 0 = the default. StoreAutoPrune "off" stops up/add/sync from
	// enforcing it by themselves (store prune --yes still does).
	StoreMaxMB int `json:"store_max_mb,omitempty"`
	// StoreMax is the limit as written: "5%" of the disk, "2GB", "800MB". It
	// wins over store_max_mb; absent both, 5% of the disk and at most 3 GB.
	StoreMax       string `json:"store_max,omitempty"`
	StoreAutoPrune string `json:"store_auto_prune,omitempty"`

	// Legacy v0.2.6 shape ({"agents":{"type":...}}) — read-only alias,
	// never written back.
	LegacyAgents *struct {
		Type string `json:"type,omitempty"`
	} `json:"agents,omitempty"`
}

type globalConfigAlias GlobalConfig

// switchWord maps a raw JSON switch value (string or bool) to "on"/"off"/"" —
// the same reading the hook path (internal/switches) applies.
func switchWord(b json.RawMessage) string {
	if len(b) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "on", "true", "1", "yes":
			return "on"
		case "off", "false", "0", "no":
			return "off"
		}
		return ""
	}
	var v bool
	if json.Unmarshal(b, &v) == nil {
		if v {
			return "on"
		}
		return "off"
	}
	return ""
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
		// A hand-typed JSON boolean in a switch key ({"input_compression": false})
		// is read as the hook path reads it: true=on, false=off.
		var aux struct {
			*globalConfigAlias
			InputCompression json.RawMessage `json:"input_compression"`
			ImageCompression json.RawMessage `json:"image_compression"`
			OutputDelegation json.RawMessage `json:"output_delegation"`
			CompressAudit    json.RawMessage `json:"compress_audit"`
			GraphInjection   json.RawMessage `json:"graph_injection"`
			All              json.RawMessage `json:"all"`
		}
		c = GlobalConfig{}
		aux.globalConfigAlias = (*globalConfigAlias)(&c)
		if err2 := json.Unmarshal(data, &aux); err2 != nil {
			return nil, fmt.Errorf("parse global config: %w", err)
		}
		c.InputCompression = switchWord(aux.InputCompression)
		c.ImageCompression = switchWord(aux.ImageCompression)
		c.OutputDelegation = switchWord(aux.OutputDelegation)
		c.CompressAudit = switchWord(aux.CompressAudit)
		c.GraphInjection = switchWord(aux.GraphInjection)
		c.All = switchWord(aux.All)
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
	Lines             int    `json:"lines,omitempty"`                // outputs up to this many lines pass through (default 25)
	Bytes             int    `json:"bytes,omitempty"`                // ...unless longer than this many bytes (default 8192)
	LineBytes         int    `json:"line_bytes,omitempty"`           // a preview line longer than this is clipped (default 400)
	MaxLines          int    `json:"max_lines,omitempty"`            // preview budget in lines (default 100, ADR 53)
	KeepDays          int    `json:"keep_days,omitempty"`            // artifacts older than this are removed on write (default 7)
	ImageMaxEdge      int    `json:"image_max_edge,omitempty"`       // an image the agent reads is shrunk to this long edge (default 1024, ADR 55)
	AgyImage          string `json:"agy_image,omitempty"`            // on | off: the agy image lane (default off; machine-only)
	ImageMode         string `json:"image_mode,omitempty"`           // off | shrink | ocr (ADR 56; default shrink, ocr is opt-in)
	ImageOCREngine    string `json:"image_ocr_engine,omitempty"`     // auto | os | command
	ImageOCRCommand   string `json:"image_ocr_command,omitempty"`    // template with {{file}}; MACHINE-ONLY: a repo's config never supplies a program to run
	ImageOCRFormat    string `json:"image_ocr_format,omitempty"`     // text | json | tesseract-tsv
	ImageOCRTimeoutMS int    `json:"image_ocr_timeout_ms,omitempty"` // default 5000
	ImageVariants     string `json:"image_variants,omitempty"`       // menu percentages, default "25,50"
	ImageSmallFloor   int    `json:"image_small_floor,omitempty"`    // lowest recommended percentage, default 25
	ImageGray         string `json:"image_gray,omitempty"`           // percentages that also get a grayscale copy; empty = none
	// ImageGrayOff is the dashboard's stash of the grayscale menu while the toggle is off (so
	// switching it back on restores a custom menu). The CLI never reads it but must keep it.
	ImageGrayOff string         `json:"image_gray_off,omitempty"`
	MaxStoreMB   int            `json:"max_store_mb,omitempty"` // artifact directory cap, oldest removed first (default 1024, ADR 54)
	ShuntMode    string         `json:"shunt_mode,omitempty"`   // off | route (ADR 2026-12-06 shunt gate; default off, route is opt-in)
	ShuntLines   int            `json:"shunt_lines,omitempty"`  // a whole read of a file over this many lines is routed to the worker (default 350)
	ShuntBytes   int            `json:"shunt_bytes,omitempty"`  // ...or over this many bytes (default 65536; catches minified one-liners)
	Smart        *CompressSmart `json:"smart,omitempty"`        // smart preview opt-outs (ADR 51); absent or true = on
}

// UnmarshalJSON reads image_gray tolerantly. An older dashboard saved it as a
// JSON boolean (and the strict decode then failed the whole config, so every
// hook silently ignored all settings). A boolean is read as the dashboard meant
// it: true = the default grayscale menu, false = none. Any other shape is ignored.
func (c *CompressConfig) UnmarshalJSON(b []byte) error {
	type plain CompressConfig
	aux := struct {
		*plain
		ImageGray    json.RawMessage `json:"image_gray"`
		ImageGrayOff json.RawMessage `json:"image_gray_off"`
	}{plain: (*plain)(c)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	// image_gray_off is only the dashboard's stash string; a hand-written non-string (true) reads
	// as absent instead of failing the whole config (ConfigWarnings reports it).
	c.ImageGrayOff = ""
	if len(aux.ImageGrayOff) > 0 {
		var off string
		if json.Unmarshal(aux.ImageGrayOff, &off) == nil {
			c.ImageGrayOff = off
		}
	}
	c.ImageGray = ""
	if len(aux.ImageGray) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(aux.ImageGray, &s) == nil {
		c.ImageGray = s
		return nil
	}
	var on bool
	if json.Unmarshal(aux.ImageGray, &on) == nil && on {
		c.ImageGray = DefaultImageGray
	}
	return nil
}

// DefaultImageGray is the grayscale menu a boolean "on" stands for.
const DefaultImageGray = "25,50"

// ConfigWarnings names the already-corrupted shapes an older dashboard left in
// <root>/config.json (a boolean image_gray, flat smart_* keys under compress).
// The loader tolerates them; the next CLI save rewrites the file in the real shape.
func ConfigWarnings(root string) []string {
	data, err := os.ReadFile(globalConfigPath(root))
	if err != nil {
		return nil
	}
	var raw struct {
		Compress map[string]json.RawMessage `json:"compress"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	var out []string
	if g, ok := raw.Compress["image_gray"]; ok {
		var s string
		if json.Unmarshal(g, &s) != nil {
			out = append(out, "config.json: compress.image_gray is not a string of percentages (an older dashboard wrote a boolean); read as "+string(g)+" — rewritten on the next config save")
		}
	}
	if g, ok := raw.Compress["image_gray_off"]; ok {
		var s string
		if json.Unmarshal(g, &s) != nil {
			out = append(out, "config.json: compress.image_gray_off is not a string (it is the dashboard's grayscale stash); ignored and dropped on the next config save")
		}
	}
	for _, k := range []string{"smart_test_run", "smart_diagnostics"} {
		if _, ok := raw.Compress[k]; ok {
			out = append(out, "config.json: compress."+k+" is ignored (the real key is compress.smart.*); dropped on the next config save")
		}
	}
	return out
}

// CompressSmart switches smart preview shapes off (false). Nil means on.
type CompressSmart struct {
	TestRun     *bool `json:"test_run,omitempty"`
	Diagnostics *bool `json:"diagnostics,omitempty"`
	Listing     *bool `json:"listing,omitempty"`
	Collapse    *bool `json:"collapse,omitempty"`
}
