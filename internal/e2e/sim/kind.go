package sim

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

var (
	pathProp   = regexp.MustCompile(`(?i)^(file_?path|filepath|path|absolute_path|target_file|file|filename|image_path)$`)
	promptProp = regexp.MustCompile(`(?i)^(prompt|task|message|instructions?|objective|query|goal)$`)
	descProp   = regexp.MustCompile(`(?i)^(description|title|name|summary)$`)
)

// kindRank prefers the canonical tool of a kind when a host offers several (Read over a notebook
// reader, view_image over a generic view for images is left to the scenario's Input/Name).
func kindRank(kind, name string) int {
	n := strings.ToLower(name)
	switch kind {
	case "read":
		for i, want := range []string{"read", "read_file", "view", "view_file", "view_image"} {
			if n == want {
				return i
			}
		}
	case "subagent":
		for i, want := range []string{"agent", "task", "spawn_subagent", "invoke_subagent", "subagent", "multi_agent_v1"} {
			if n == want {
				return i
			}
		}
	}
	return 50
}

// ResolveKind picks the offered tool of a kind (trace.ToolKind of its name) and builds its input
// from the tool's own schema. No per-host table: the schema decides.
func ResolveKind(tools []wire.Tool, kind, path, prompt string, input map[string]any) (string, map[string]any, error) {
	var cands []wire.Tool
	for _, t := range tools {
		if trace.ToolKind(t.Name) == kind {
			cands = append(cands, t)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		ri, rj := kindRank(kind, cands[i].Name), kindRank(kind, cands[j].Name)
		if ri != rj {
			return ri < rj
		}
		return cands[i].Name < cands[j].Name
	})
	if len(cands) == 0 {
		var names []string
		for _, t := range tools {
			names = append(names, t.Name)
		}
		b, _ := json.Marshal(names)
		return "", nil, fmt.Errorf("sim: no %s tool among the host's tools %s", kind, b)
	}
	t := cands[0]
	props, _ := t.Schema["properties"].(map[string]any)
	in := map[string]any{}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case path != "" && pathProp.MatchString(k):
			if _, set := in["__path"]; !set {
				in[k], in["__path"] = path, true
			}
		case prompt != "" && promptProp.MatchString(k):
			in[k] = prompt
		case prompt != "" && descProp.MatchString(k) && k != "name":
			in[k] = "scripted e2e subtask"
		}
	}
	delete(in, "__path")
	for k, v := range input {
		if _, has := props[k]; has {
			in[k] = v
		}
	}
	req, _ := t.Schema["required"].([]any)
	for _, r := range req {
		k, _ := r.(string)
		if _, set := in[k]; set || k == "" {
			continue
		}
		p, _ := props[k].(map[string]any)
		in[k] = fill(k, p)
	}
	return t.Name, in, nil
}
