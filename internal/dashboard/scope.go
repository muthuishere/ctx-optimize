package dashboard

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/projroot"
	"github.com/muthuishere/ctx-optimize/internal/store"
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

func globalSwitchField(g *store.GlobalConfig, key string) *string {
	switch key {
	case switches.InputCompression:
		return &g.InputCompression
	case switches.ImageCompression:
		return &g.ImageCompression
	case switches.OutputDelegation:
		return &g.OutputDelegation
	case switches.CompressAudit:
		return &g.CompressAudit
	case switches.GraphInjection:
		return &g.GraphInjection
	case switches.All:
		return &g.All
	}
	return nil
}

func projectSwitchField(p *project.Config, key string) *string {
	switch key {
	case switches.InputCompression:
		return &p.InputCompression
	case switches.ImageCompression:
		return &p.ImageCompression
	case switches.OutputDelegation:
		return &p.OutputDelegation
	case switches.CompressAudit:
		return &p.CompressAudit
	case switches.GraphInjection:
		return &p.GraphInjection
	case switches.All:
		return &p.All
	}
	return nil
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
	switch b.Scope {
	case "global":
		g, err := store.LoadGlobalConfig(s.root)
		if err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		file = filepath.Join(s.root, "config.json")
		before := audit.FileHash(file)
		if b.Key == switches.Shunt {
			if g.Compress == nil {
				g.Compress = &store.CompressConfig{}
			}
			g.Compress.ShuntMode = shuntWordOf(v)
		} else {
			*globalSwitchField(g, b.Key) = v
		}
		if err := store.SaveGlobalConfig(s.root, g); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		_ = audit.Append(s.root, audit.Line{Actor: "dashboard", Action: "scope.set " + b.Key + "=" + orUnset(v) + " --global",
			Target: file, BeforeHash: before, AfterHash: audit.FileHash(file)})
	case "project":
		if b.Path == "" {
			jsonError(w, http.StatusBadRequest, "project scope needs a path")
			return
		}
		if fi, err := os.Stat(b.Path); err != nil || !fi.IsDir() {
			jsonError(w, http.StatusBadRequest, "path is not a directory: "+b.Path)
			return
		}
		root := projroot.WriteRoot(b.Path) // the same resolver the CLI and the hooks use
		p, err := project.Load(root)
		if err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		file = filepath.Join(root, filepath.FromSlash(project.FileName))
		before := audit.FileHash(file)
		if b.Key == switches.Shunt {
			if p.Compress == nil {
				p.Compress = &store.CompressConfig{}
			}
			p.Compress.ShuntMode = shuntWordOf(v)
		} else {
			*projectSwitchField(p, b.Key) = v
		}
		if err := project.Save(root, p); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		_ = audit.Append(s.root, audit.Line{Actor: "dashboard", Action: "scope.set " + b.Key + "=" + orUnset(v) + " --project",
			Target: file, BeforeHash: before, AfterHash: audit.FileHash(file)})
	default:
		jsonError(w, http.StatusBadRequest, "scope must be global or project")
		return
	}
	jsonOK(w, s.readScope(b.Path))
}
