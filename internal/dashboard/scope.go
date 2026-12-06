package dashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/projroot"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// The scope view (ADR 2026-12-06-config-scope, 11): every switch with its value in
// each scope, the effective value and WHY. A write goes to exactly ONE scope's file.

type scopeRow struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Class     string `json:"class"` // plain | gated
	Default   string `json:"default"`
	Global    string `json:"global"`  // on | off | unset
	Project   string `json:"project"` // on | off | unset
	Effective string `json:"effective"`
	Source    string `json:"source"` // default | global | project
	Why       string `json:"why"`
}

type scopeState struct {
	GlobalFile  string     `json:"global_file"`
	ProjectDir  string     `json:"project_dir"`  // "" = no project config found from path
	ProjectFile string     `json:"project_file"` // where a project write goes (existing config, else the repo root)
	Rows        []scopeRow `json:"switches"`
}

func orUnset(v string) string {
	if v == "" {
		return "unset"
	}
	return v
}

func (s *server) readScope(path string) scopeState {
	st := switches.Load(s.root, path)
	out := scopeState{GlobalFile: filepath.Join(s.root, "config.json"), ProjectDir: st.ProjectDir}
	if path != "" {
		out.ProjectFile = filepath.Join(projroot.WriteRoot(path), filepath.FromSlash(project.FileName))
	}
	for _, k := range switches.Keys {
		r := st.Effective(k)
		class, def := "plain", "off"
		if switches.Gated(k) {
			class = "gated"
		}
		if k == switches.GraphInjection {
			def = "on"
		}
		if k == switches.All {
			class, def = "master", "unset"
		}
		eff := "off"
		if r.On {
			eff = "on"
		}
		why := r.Why()
		if st.IgnoredProject(k) {
			why += " (project on ignored: repo not trusted, run ctx-optimize trust)"
		}
		out.Rows = append(out.Rows, scopeRow{Key: k, Label: switches.Display(k), Class: class, Default: def,
			Global: orUnset(st.Global.Get(k)), Project: orUnset(st.ProjectRaw.Get(k)),
			Effective: eff, Source: r.Source, Why: why})
	}
	return out
}

func (s *server) handleScope(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		path := r.URL.Query().Get("path")
		if path != "" {
			if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
				jsonError(w, http.StatusBadRequest, "path is not a directory: "+path)
				return
			}
		}
		jsonOK(w, s.readScope(path))
	case http.MethodPut:
		s.mutation(http.MethodPut, s.handleScopePut)(w, r)
	default:
		jsonError(w, http.StatusMethodNotAllowed, "method "+r.Method+" not allowed")
	}
}

// storedWord reads a stored switch value (string or JSON bool) as on|off, "" when unset or garbage.
func storedWord(v any) string {
	switch x := v.(type) {
	case string:
		w, _ := switches.Normalize(x)
		return w
	case bool:
		if x {
			return "on"
		}
		return "off"
	}
	return ""
}

// ordObj is a JSON object that keeps its keys in file order and each value's bytes untouched,
// so editing one key leaves a committed config's layout and escapes (a literal &) as they were.
type ordObj struct {
	keys []string
	vals map[string]json.RawMessage
}

func parseOrd(data []byte) (*ordObj, error) {
	o := &ordObj{vals: map[string]json.RawMessage{}}
	if len(bytes.TrimSpace(data)) == 0 {
		return o, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("not a JSON object")
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, _ := kt.(string)
		var rm json.RawMessage
		if err := dec.Decode(&rm); err != nil {
			return nil, err
		}
		o.set(k, rm)
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return nil, err
	}
	return o, nil
}

func (o *ordObj) set(k string, v json.RawMessage) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *ordObj) del(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

// quote encodes a string without HTML escaping (& < > stay literal).
func quote(s string) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return json.RawMessage(bytes.TrimRight(b.Bytes(), "\n"))
}

func (o *ordObj) compact() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(quote(k))
		b.WriteByte(':')
		b.Write(o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}

// setSwitchRaw sets one switch key in one config file by editing the file's own JSON object,
// so every key the typed config does not know (and every other setting, in its original order
// and spelling) survives. Shunt is stored as compress.shunt_mode. It reports whether anything
// changed: a value equal to what the file already says (JSON true counts as on) writes nothing.
func setSwitchRaw(file, key, v string) (bool, error) {
	mode := os.FileMode(0o644)
	var data []byte
	if d, err := os.ReadFile(file); err == nil {
		data = d
		if st, serr := os.Stat(file); serr == nil {
			mode = st.Mode().Perm()
		}
	}
	raw, err := parseOrd(data)
	if err != nil {
		return false, fmt.Errorf("malformed %s: %v", file, err)
	}
	var comp *ordObj
	if rc, ok := raw.vals["compress"]; ok {
		if c, cerr := parseOrd(rc); cerr == nil {
			comp = c
		}
	}
	var cur string
	if key == switches.Shunt {
		if comp != nil {
			var m string
			_ = json.Unmarshal(comp.vals["shunt_mode"], &m)
			switch strings.ToLower(strings.TrimSpace(m)) {
			case "route":
				cur = "on"
			case "off":
				cur = "off"
			}
		}
	} else {
		var anyV any
		_ = json.Unmarshal(raw.vals[key], &anyV)
		cur = storedWord(anyV)
	}
	if cur == v {
		return false, nil
	}
	if key == switches.Shunt {
		if v == "" {
			if comp != nil {
				comp.del("shunt_mode")
				if len(comp.keys) == 0 {
					raw.del("compress")
				} else {
					raw.set("compress", comp.compact())
				}
			}
		} else {
			if comp == nil {
				comp = &ordObj{vals: map[string]json.RawMessage{}}
			}
			comp.set("shunt_mode", quote(shuntWordOf(v)))
			raw.set("compress", comp.compact())
		}
	} else if v == "" {
		raw.del(key)
	} else {
		raw.set(key, quote(v))
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return false, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw.compact(), "", "  "); err != nil {
		return false, err
	}
	out.WriteByte('\n')
	tmp := file + ".tmp.ctxopt"
	if err := os.WriteFile(tmp, out.Bytes(), mode); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, file)
}

func shuntWordOf(v string) string {
	switch v {
	case "on":
		return "route"
	case "off":
		return "off"
	}
	return ""
}

type scopePutBody struct {
	Scope string `json:"scope"` // global | project
	Path  string `json:"path"`  // the project directory (project scope only)
	Key   string `json:"key"`
	Value string `json:"value"` // on | off | unset
}

func (s *server) handleScopePut(w http.ResponseWriter, r *http.Request) {
	var b scopePutBody
	if !decodeBody(w, r, &b) {
		return
	}
	if !switches.IsKey(b.Key) {
		jsonError(w, http.StatusBadRequest, "unknown switch "+b.Key)
		return
	}
	v, err := switches.NormalizeOrUnset(b.Value)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	var file string
	var label string
	switch b.Scope {
	case "global":
		file, label = filepath.Join(s.root, "config.json"), "--global"
	case "project":
		if b.Path == "" {
			jsonError(w, http.StatusBadRequest, "project scope needs a path")
			return
		}
		if fi, err := os.Stat(b.Path); err != nil || !fi.IsDir() {
			jsonError(w, http.StatusBadRequest, "path is not a directory: "+b.Path)
			return
		}
		// the same resolver the CLI and the hooks use
		file, label = filepath.Join(projroot.WriteRoot(b.Path), filepath.FromSlash(project.FileName)), "--project"
	default:
		jsonError(w, http.StatusBadRequest, "scope must be global or project")
		return
	}
	before := audit.FileHash(file)
	changed, err := setSwitchRaw(file, b.Key, v)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if changed { // an unchanged value is a no-op: no write, no audit row
		_ = audit.Append(s.root, audit.Line{Actor: "dashboard", Action: "scope.set " + b.Key + "=" + orUnset(v) + " " + label,
			Target: file, BeforeHash: before, AfterHash: audit.FileHash(file)})
	}
	jsonOK(w, s.readScope(b.Path))
}
