// Package switches resolves the on/off switches for compression, image
// shrink and output delegation (ADR 2026-11-29-config-switches). It is read on
// the hook hot path, so it only parses two small JSON files — no process, no
// store scan.
package switches

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Key names, as typed in `ctx-optimize config <key> on|off`.
const (
	InputCompression = "input_compression"
	ImageCompression = "image_compression"
	OutputDelegation = "output_delegation"
	// CompressAudit is the measurement switch (ADR 2026-11-30-audit-switch-store-cap):
	// whether the hooks write compress.ndjson rows. NOT the mutation log (audit.ndjson).
	CompressAudit = "compress_audit"
	All           = "all"
)

// Keys lists the switches in display order.
var Keys = []string{InputCompression, ImageCompression, OutputDelegation, CompressAudit, All}

// IsKey reports whether name is one of the switch keys.
func IsKey(name string) bool {
	for _, k := range Keys {
		if k == name {
			return true
		}
	}
	return false
}

// Normalize maps on|off|true|false|1|0|yes|no (any case) to "on" or "off".
func Normalize(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "1", "yes":
		return "on", nil
	case "off", "false", "0", "no":
		return "off", nil
	}
	return "", fmt.Errorf("invalid value %q — use on or off", v)
}

// Values is one scope's raw values: "" (unset), "on" or "off".
type Values struct {
	InputCompression string
	ImageCompression string
	OutputDelegation string
	CompressAudit    string
	All              string
}

// Get returns the raw value for a key.
func (v Values) Get(key string) string {
	switch key {
	case InputCompression:
		return v.InputCompression
	case ImageCompression:
		return v.ImageCompression
	case OutputDelegation:
		return v.OutputDelegation
	case CompressAudit:
		return v.CompressAudit
	case All:
		return v.All
	}
	return ""
}

// raw keeps each value undecoded so one bad key cannot make the file unreadable.
type raw map[string]json.RawMessage

// norm reads one key: strings through Normalize, JSON booleans as on/off,
// anything else (garbage, numbers, null) is unset.
func (r raw) norm(key string) string {
	b, ok := r[key]
	if !ok {
		return ""
	}
	var str string
	if json.Unmarshal(b, &str) == nil {
		v, _ := Normalize(str)
		return v
	}
	var bv bool
	if json.Unmarshal(b, &bv) == nil {
		if bv {
			return "on"
		}
		return "off"
	}
	return ""
}

func readFile(path string) (Values, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Values{}, false
	}
	var r raw
	if json.Unmarshal(data, &r) != nil {
		return Values{}, false // unreadable config never disables anything
	}
	return Values{InputCompression: r.norm(InputCompression), ImageCompression: r.norm(ImageCompression),
		OutputDelegation: r.norm(OutputDelegation), CompressAudit: r.norm(CompressAudit), All: r.norm(All)}, true
}

// State is the resolved view: per key the raw winning value and its source.
type State struct {
	Global, Project Values
	HasProject      bool
}

// Load reads <storeRoot>/config.json and the nearest .ctxoptimize/config.json
// walking up from startDir ("" skips the project scope).
func Load(storeRoot, startDir string) State {
	var s State
	s.Global, _ = readFile(filepath.Join(storeRoot, "config.json"))
	if startDir == "" {
		return s
	}
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return s
	}
	for {
		if v, ok := readFile(filepath.Join(dir, ".ctxoptimize", "config.json")); ok {
			s.Project, s.HasProject = v, true
			return s
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return s
		}
		dir = parent
	}
}

// Resolved is one key's effective answer.
type Resolved struct {
	On     bool
	Source string // default | global | project
	// Key is the key that decided it (the feature itself, or "all").
	Key string
}

// own resolves a single key in isolation: project, else global, else "" (unset).
func (s State) own(key string) (string, string) {
	if v := s.Project.Get(key); v != "" {
		return v, "project"
	}
	if v := s.Global.Get(key); v != "" {
		return v, "global"
	}
	return "", "default"
}

// Effective resolves one key. Everything ships dark (ADR 2026-11-29-switches-
// default-off): nothing set means off. all=off beats every key; an explicit
// key value (on or off) beats all=on; an unset key follows all=on.
func (s State) Effective(key string) Resolved {
	if key == CompressAudit { // measurement is its own switch: "all" (on or off) never touches it
		if v, src := s.own(key); v != "" {
			return Resolved{On: v == "on", Source: src, Key: key}
		}
		return Resolved{On: false, Source: "default", Key: key}
	}
	allV, allSrc := s.own(All)
	if key == All {
		return Resolved{On: allV == "on", Source: allSrc, Key: All}
	}
	if allV == "off" {
		return Resolved{On: false, Source: allSrc, Key: All}
	}
	if v, src := s.own(key); v != "" {
		return Resolved{On: v == "on", Source: src, Key: key}
	}
	if allV == "on" {
		return Resolved{On: true, Source: allSrc, Key: All}
	}
	return Resolved{On: false, Source: "default", Key: key}
}

// Enabled is the hot-path question: is this feature on from startDir?
func Enabled(storeRoot, startDir, key string) bool {
	return Load(storeRoot, startDir).Effective(key).On
}

// Display is the user-facing name of a key: the compression pair is spoken as
// "input-compress text" / "input-compress image"; the stored keys keep their names so
// existing config files and old spellings keep working.
func Display(key string) string {
	switch key {
	case InputCompression:
		return "input-compress text"
	case ImageCompression:
		return "input-compress image"
	case CompressAudit:
		return "input-compress audit"
	}
	return key
}

// OffMessage is the one-line refusal naming the key that turned a feature off.
func (r Resolved) OffMessage(feature string) string {
	if r.Source == "default" {
		return fmt.Sprintf("%s is off (nothing is switched on yet) — ctx-optimize config %s on [--project] to enable", feature, Display(r.Key))
	}
	return fmt.Sprintf("%s is switched off (%s = off, %s) — ctx-optimize config %s on [--project] to re-enable", feature, Display(r.Key), r.Source, Display(r.Key))
}
