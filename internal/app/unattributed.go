package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/analyze"
	"github.com/muthuishere/ctx-optimize/internal/schema"
)

func edgesInto(edges []schema.Edge, id string) []schema.Edge {
	var in []schema.Edge
	for _, e := range edges {
		if e.Target == id {
			in = append(in, e)
		}
	}
	return in
}

// unattributed is what change-plan and affected say when call sites of the target could not be placed
// (ADR 2026-12-22-change-plan-unattributed).
type unattributed struct {
	AmbiguousCallers          int      `json:"ambiguous_callers"`
	UnresolvedReceiverCallers int      `json:"unresolved_receiver_callers,omitempty"`
	TestsIncomplete           bool     `json:"tests_incomplete"`
	PossibleTests             []string `json:"possible_tests"`
	text                      string
}

// unattributedFor returns nil when card would print no notice. edges need only hold the edges into the target.
// A test file the walk reached on a fact is listed there only; a "contains" row is not proof (under
// --include-ambiguous it can hang off a maybe).
func unattributedFor(c *analyze.CardData, edges []schema.Edge, impacts []analyze.Impact) *unattributed {
	if c.AmbiguousCallers == 0 {
		return nil
	}
	u := &unattributed{c.AmbiguousCallers, c.UnresolvedReceiverCallers, true, []string{}, ""}
	for _, e := range edges {
		file, _, _ := strings.Cut(e.Source, "::")
		if e.Confidence == schema.Ambiguous && e.Relation == "calls" && e.Target == c.Node.ID && testPathRe.MatchString(file) {
			u.PossibleTests = append(u.PossibleTests, file)
		}
	}
	slices.Sort(u.PossibleTests)
	u.PossibleTests = slices.DeleteFunc(slices.Compact(u.PossibleTests), func(file string) bool {
		return slices.ContainsFunc(impacts, func(im analyze.Impact) bool {
			return im.Node.Source == file && im.Via != "contains" && im.Confidence != schema.Ambiguous
		})
	})
	tests := "no further test file among those call sites; confirm with the grep above"
	if len(u.PossibleTests) > 0 {
		tests = "possible tests (unattributed call sites, NOT confirmed): " + analyze.SafeLine(strings.Join(u.PossibleTests, ", "))
	}
	u.text = analyze.UnattributedNotice(c) + "tests to run: INCOMPLETE — " + tests + "\n"
	return u
}

// indexedIncoming reads the target's incoming edges on the index path, which loads no graph.
func indexedIncoming(storeRoot, key, id string) ([]schema.Edge, error) {
	s, err := openRead(storeRoot, key)
	if err != nil {
		return nil, err
	}
	lk, ok := s.OpenLookup()
	if !ok {
		return nil, fmt.Errorf("affected: the store index went away while reading")
	}
	defer lk.Close()
	return lk.EdgesTo(id)
}
