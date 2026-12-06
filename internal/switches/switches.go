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

	"github.com/muthuishere/ctx-optimize/internal/projroot"
	"github.com/muthuishere/ctx-optimize/internal/trust"
)

// Key names, as typed in `ctx-optimize config <key> on|off`.
const (
	InputCompression = "input_compression"
	ImageCompression = "image_compression"
	OutputDelegation = "output_delegation"
	// CompressAudit is the measurement switch (ADR 2026-11-30-audit-switch-store-cap):
	// whether the hooks write compress.ndjson rows. NOT the mutation log (audit.ndjson).
	CompressAudit = "compress_audit"
	// Shunt is the PreToolUse routing gate (ADR 2026-12-06-shunt-gate). Its stored
	// form is compress.shunt_mode (route = on, off = off), so existing configs
	// keep working; it is a switch here so all=off and the machine veto reach it.
	Shunt = "shunt"
	// GraphInjection is the user-prompt / session-start hooks printing the graph
	// pointer (ADR 2026-12-06-config-scope). The one switch that is ON by default.
	GraphInjection = "graph_injection"
	All            = "all"
)

// Keys lists the switches in display order.
var Keys = []string{InputCompression, ImageCompression, OutputDelegation, CompressAudit, Shunt, GraphInjection, All}

// Gated reports the switches that install, execute, route or write to the
// user's files. A GLOBAL explicit off on one of these beats a project on: a repo
// may narrow such a feature but never widen past a stated machine decision.
func Gated(key string) bool {
	return key == OutputDelegation || key == CompressAudit || key == Shunt
}

// defaultOn: only the graph pointer ships on (it did before it was a switch).
func defaultOn(key string) bool { return key == GraphInjection }

// exemptFromAllOn: all=on never enables these (audit is its own switch; shunt
// is opt-in routing; the graph pointer is on already).
func exemptFromAllOn(key string) bool {
	return key == CompressAudit || key == Shunt || key == GraphInjection
}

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

// NormalizeOrUnset is Normalize plus the inherit words: "unset" and "inherit"
// (any case) return "" meaning "delete the key from this scope".
func NormalizeOrUnset(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "unset", "inherit":
		return "", nil
	}
	n, err := Normalize(v)
	if err != nil {
		return "", fmt.Errorf("invalid value %q — use on, off, or unset (inherit)", v)
	}
	return n, nil
}

// Values is one scope's raw values: "" (unset), "on" or "off".
type Values struct {
	InputCompression string
	ImageCompression string
	OutputDelegation string
	CompressAudit    string
	Shunt            string
	GraphInjection   string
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
	case Shunt:
		return v.Shunt
	case GraphInjection:
		return v.GraphInjection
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

// shuntWord reads compress.shunt_mode as a switch word: route = on, off = off.
func (r raw) shuntWord() string {
	b, ok := r["compress"]
	if !ok {
		return ""
	}
	var c map[string]json.RawMessage
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	var mode string
	if json.Unmarshal(c["shunt_mode"], &mode) != nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "route":
		return "on"
	case "off":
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
		OutputDelegation: r.norm(OutputDelegation), CompressAudit: r.norm(CompressAudit),
		Shunt: r.shuntWord(), GraphInjection: r.norm(GraphInjection), All: r.norm(All)}, true
}

// State is the resolved view: per key the raw winning value and its source.
type State struct {
	Global, Project Values
	// ProjectRaw is what the project file says, before the trust rule below dropped any
	// value from Project (the CLI and the dashboard show it next to the effective value).
	ProjectRaw Values
	HasProject bool
	ProjectDir string // the project root the project values came from ("" = none found)
	// Ignored lists the gated keys whose project "on" was not honoured because the repo is
	// not trusted and the global does not say on (ADR 2026-12-06-config-scope, decision 2).
	Ignored []string
}

// Load reads <storeRoot>/config.json and the nearest .ctxoptimize/config.json
// walking up from startDir ("" skips the project scope). The walk is
// projroot.Find, the one resolver every project read and write shares.
func Load(storeRoot, startDir string) State {
	var s State
	s.Global, _ = readFile(filepath.Join(storeRoot, "config.json"))
	if startDir == "" {
		return s
	}
	if dir, ok := projroot.Find(startDir); ok {
		// An unreadable project config never disables anything: it reads as unset.
		s.Project, s.HasProject = readFile(filepath.Join(dir, filepath.FromSlash(projroot.RelConfig)))
		s.ProjectDir = dir
		s.ProjectRaw = s.Project
		s.gateProject(storeRoot)
	}
	return s
}

// gateProject applies the trust rule: a project may turn on a gated key (output delegation,
// audit, shunt routing) only if the repo is trusted (the trust record) or the global already
// says on. Otherwise the project value reads as unset, so a fresh clone cannot switch on file
// writes or routing to an agent it ships. A project off, or any value for a plain key, is
// untouched. The trust check hashes the repo, so it runs only when a project on would change
// the answer.
func (s *State) gateProject(storeRoot string) {
	var pending []string
	for _, k := range []string{OutputDelegation, CompressAudit, Shunt} {
		if s.Project.Get(k) == "on" && s.Global.Get(k) == "" {
			pending = append(pending, k)
		}
	}
	if len(pending) == 0 || trust.Trusted(storeRoot, s.ProjectDir) {
		return
	}
	for _, k := range pending {
		s.Project = s.Project.with(k, "")
	}
	s.Ignored = pending
}

// with returns v with one key replaced.
func (v Values) with(key, val string) Values {
	switch key {
	case InputCompression:
		v.InputCompression = val
	case ImageCompression:
		v.ImageCompression = val
	case OutputDelegation:
		v.OutputDelegation = val
	case CompressAudit:
		v.CompressAudit = val
	case Shunt:
		v.Shunt = val
	case GraphInjection:
		v.GraphInjection = val
	case All:
		v.All = val
	}
	return v
}

// IgnoredProject reports whether the project's "on" for key was dropped for want of trust.
func (s State) IgnoredProject(key string) bool {
	for _, k := range s.Ignored {
		if k == key {
			return true
		}
	}
	return false
}

// UntrustedNote is the one-line warning for an ignored project value (empty when none).
func (s State) UntrustedNote(key string) string {
	if !s.IgnoredProject(key) {
		return ""
	}
	return fmt.Sprintf("this repo sets %s on, but it is not trusted, so that is ignored — ask the user to run: ctx-optimize trust", Display(key))
}

// Resolved is one key's effective answer.
type Resolved struct {
	On     bool
	Source string // default | global | project
	// Key is the key that decided it (the feature itself, or "all").
	Key string
	// Vetoes: a project on was overridden by the global explicit off of a gated key.
	Vetoes bool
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

// Effective resolves one key (ADR 2026-12-06-config-scope, decision 2). In order:
//  1. all=off in either scope (global first) turns every key off — audit and graph
//     injection excepted: audit is its own switch; the graph pointer was never covered
//     by all=off (ADR: unchanged), only its own explicit graph-injection off stops it.
//  2. machine veto: a GLOBAL explicit off on a gated key (Gated) wins over a project on.
//  3. the project's explicit value, then the global explicit value.
//  4. all=on enables an unset key, except audit, shunt and graph injection.
//  5. the default: off, except graph injection (on).
func (s State) Effective(key string) Resolved {
	allV, allSrc := s.own(All)
	if key == All {
		return Resolved{On: allV == "on", Source: allSrc, Key: All}
	}
	if key != CompressAudit && key != GraphInjection && allV == "off" {
		return Resolved{On: false, Source: allSrc, Key: All}
	}
	if Gated(key) && s.Global.Get(key) == "off" {
		return Resolved{On: false, Source: "global", Key: key, Vetoes: s.Project.Get(key) == "on"}
	}
	if v, src := s.own(key); v != "" {
		return Resolved{On: v == "on", Source: src, Key: key}
	}
	if allV == "on" && !exemptFromAllOn(key) {
		return Resolved{On: true, Source: allSrc, Key: All}
	}
	return Resolved{On: defaultOn(key), Source: "default", Key: key}
}

// Why says in one phrase what decided a resolved value, for the CLI and the dashboard.
func (r Resolved) Why() string {
	switch {
	case r.Vetoes:
		return "vetoed by global off"
	case r.Key == All && r.Source != "default":
		return "all, " + r.Source
	case r.Source == "default":
		return "default"
	}
	return r.Source
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// Unreachable explains, when a scope's explicit value want would NOT be the
// effective value, why (empty when it takes effect). It is the warning printed
// after `config <key> on --project` under a global all=off or a machine veto.
func (s State) Unreachable(key string, want bool) string {
	r := s.Effective(key)
	if r.On == want {
		return ""
	}
	switch {
	case want && s.IgnoredProject(key):
		return "effective value stays off — " + s.UntrustedNote(key)
	case r.Vetoes:
		return fmt.Sprintf("effective value stays %s — a global %s = off is a machine veto over a project on (unset it, or turn it on globally, to allow this repo)", onOff(r.On), Display(key))
	case r.Key == All:
		return fmt.Sprintf("effective value stays %s — all=%s (%s) overrides it", onOff(r.On), onOff(r.On), r.Source)
	}
	return fmt.Sprintf("effective value stays %s (%s)", onOff(r.On), r.Source)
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
	case GraphInjection:
		return "graph-injection"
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
