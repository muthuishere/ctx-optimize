package code

import "github.com/muthuishere/ctx-optimize/internal/schema"

// Functions bound to a name in the JS family (ADR 2026-12-22-const-bound-functions):
// `const f = () => …` at module scope, and a class field holding a function.
// Neither is a declaration node type in the grammars, so LangSpec.Decls cannot
// name them: what makes them one is the VALUE and the ANCESTRY.

// constFunc is one bound function: its kind and name, and the record its
// statement starts at (signature, doc and location come from there, so
// `export const` is part of what a reader sees).
type constFunc struct {
	kind, name string
	start      int
}

// boundFunction reports whether raw[i] (a declarator or class field) binds a
// function. ancestors are the NAMED records enclosing i, outermost first. A
// local — anything inside a function, callback, block or object literal — is
// never one.
func boundFunction(raw []RawNode, i int, ancestors []int, typeOf, text func(RawNode) string) (constFunc, bool) {
	var none constFunc
	kind, nameType := "function", "identifier"
	switch typeOf(raw[i]) {
	case "variable_declarator":
	case "public_field_definition", "field_definition":
		kind, nameType = "method", "property_identifier"
	default:
		return none, false
	}

	var name string
	value, first := "", -1
	for j := i + 1; j < len(raw) && raw[j].Depth > raw[i].Depth; j++ {
		if raw[j].Depth != raw[i].Depth+1 || !raw[j].Named {
			continue
		}
		t := typeOf(raw[j])
		if t == "comment" {
			continue
		}
		if name == "" && (t == nameType || (kind == "method" && t == "private_property_identifier")) {
			name = text(raw[j])
		}
		if first < 0 {
			first = j
		}
		value = t
	}
	switch value {
	case "arrow_function", "function_expression", "function", "generator_function":
	default:
		return none, false
	}
	// A destructuring pattern in the name slot leaves name empty.
	if name == "" || (kind == "function" && typeOf(raw[first]) != nameType) {
		return none, false
	}

	start := i
	if kind == "method" {
		if len(ancestors) == 0 || typeOf(raw[ancestors[len(ancestors)-1]]) != "class_body" {
			return none, false
		}
		return constFunc{kind, name, start}, true
	}
	// Module scope: nothing but the statement itself between here and program.
	for k := len(ancestors) - 1; k >= 0; k-- {
		switch typeOf(raw[ancestors[k]]) {
		case "program":
		case "export_statement":
			start = ancestors[k]
		case "lexical_declaration", "variable_declaration":
			// Only the FIRST declarator owns the statement's line and comment.
			if firstNamedChild(raw, ancestors[k]) != i {
				return constFunc{kind, name, i}, moduleLevel(raw, ancestors[:k], typeOf)
			}
			start = ancestors[k]
		default:
			return none, false
		}
	}
	return constFunc{kind, name, start}, true
}

// dropShadowedBound removes a bound function whose id another declaration
// already holds (TS: `interface X` beside `const X = () => …`).
func dropShadowedBound(nodes []schema.Node) []schema.Node {
	declared := map[string]bool{}
	for _, n := range nodes {
		if n.Metadata["calls"] != "untracked" {
			declared[n.ID] = true
		}
	}
	out := nodes[:0]
	for _, n := range nodes {
		if n.Metadata["calls"] != "untracked" || !declared[n.ID] {
			out = append(out, n)
		}
	}
	return out
}

func moduleLevel(raw []RawNode, ancestors []int, typeOf func(RawNode) string) bool {
	for _, a := range ancestors {
		if t := typeOf(raw[a]); t != "program" && t != "export_statement" {
			return false
		}
	}
	return true
}

func firstNamedChild(raw []RawNode, i int) int {
	for j := i + 1; j < len(raw) && raw[j].Depth > raw[i].Depth; j++ {
		if raw[j].Named && raw[j].Depth == raw[i].Depth+1 {
			return j
		}
	}
	return -1
}
