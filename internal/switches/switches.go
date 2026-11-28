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
	All              = "all"
)

// Keys lists the switches in display order.
var Keys = []string{InputCompression, ImageCompression, OutputDelegation, All}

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
		OutputDelegation: r.norm(OutputDelegation), All: r.norm(All)}, true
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

// own resolves a single key in isolation: project, else global, else on.
func (s State) own(key string) (bool, string) {
	if v := s.Project.Get(key); v != "" {
		return v == "on", "project"
	}
	if v := s.Global.Get(key); v != "" {
		return v == "on", "global"
	}
	return true, "default"
}

// Effective is effective(all) AND effective(key). When all is off it is the
// deciding key and source.
func (s State) Effective(key string) Resolved {
	if key == All {
		on, src := s.own(All)
		return Resolved{On: on, Source: src, Key: All}
	}
	if allOn, src := s.own(All); !allOn {
		return Resolved{On: false, Source: src, Key: All}
	}
	on, src := s.own(key)
	return Resolved{On: on, Source: src, Key: key}
}

// Enabled is the hot-path question: is this feature on from startDir?
func Enabled(storeRoot, startDir, key string) bool {
	return Load(storeRoot, startDir).Effective(key).On
}

// OffMessage is the one-line refusal naming the key that turned a feature off.
func (r Resolved) OffMessage(feature string) string {
	return fmt.Sprintf("%s is switched off (%s = off, %s) — ctx-optimize config %s on [--project] to re-enable", feature, r.Key, r.Source, r.Key)
}
