package analyze

import (
	"errors"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

func def(id, label, kind string) schema.Node {
	source, _, _ := strings.Cut(id, "::")
	return schema.Node{ID: id, Label: label, Kind: kind, Source: source}
}

// ADR 2026-12-22-bare-member-name-resolve.
func TestResolveMemberNames(t *testing.T) {
	nodes := []schema.Node{
		def("hono.ts::Hono.addRoute", "Hono.addRoute", "method"),
		def("hono.test.ts::addRoute helper route", "addRoute helper route", "function"),
		def("s.go::Scheduler.assume", "Scheduler.assume", "method"),
		def("c.go::assumeCache.Assume", "assumeCache.Assume", "method"),
		def("J.cs::N.JsonConvert.Serialize", "N.JsonConvert.Serialize", "method"),
		def("J.cs::N.JsonConvert.Serialize#2", "N.JsonConvert.Serialize", "method"),
		def("W.cs::N.Writer.Serialize", "N.Writer.Serialize", "method"),
		def("a/c.ts::Client.get", "Client.get", "method"),
		def("b/c.ts::Client.get", "Client.get", "method"),
		def("k.go::Kubelet.Run", "Kubelet.Run", "method"),
		def("pkg/k_test.go::Fake.Run", "Fake.Run", "method"),
		def("x.go::bare", "bare", "function"),
		def("y.go::Other.bare", "Other.bare", "method"),
		def("y.go::Owner.bare2", "Owner.bare2", "method"),
		def("z.go::bare2", "bare2", "function"),
	}
	for input, want := range map[string]struct{ id, via string }{
		"addRoute":              {"hono.ts::Hono.addRoute", "member-name"},
		"addRoute()":            {"hono.ts::Hono.addRoute", "member-name"},
		"ADDROUTE":              {"hono.ts::Hono.addRoute", "member-name"},
		"Hono::addRoute":        {"hono.ts::Hono.addRoute", "exact-label"},
		"JsonConvert.Serialize": {"J.cs::N.JsonConvert.Serialize", "qualified-suffix"},
		"x.y.Kubelet.Run":       {"k.go::Kubelet.Run", "qualified-suffix"},
		"Run":                   {"k.go::Kubelet.Run", "member-name"}, // non-test beats test
		"Owner.bare2":           {"y.go::Owner.bare2", "exact-label"},
		"pkg.Owner.bare2":       {"y.go::Owner.bare2", "qualified-suffix"}, // not z.go's bare2
		"pkg.bare":              {"x.go::bare", "last-segment"},
	} {
		n, via, err := ResolveVia(nodes, input)
		if err != nil || n.ID != want.id || via != want.via {
			t.Errorf("%q = %v via %q err %v, want %s via %s", input, n, via, err, want.id, want.via)
		}
	}
	// Two real definitions still refuse, listing only those.
	for input, count := range map[string]int{"assume": 2, "Serialize": 2, "Client.get": 0, "get": 2} {
		n, via, err := ResolveVia(nodes, input)
		if count == 0 { // exact-label: today's deterministic pick, unchanged
			if err != nil || via != "exact-label" {
				t.Errorf("%q: via %q err %v", input, via, err)
			}
			continue
		}
		var amb *AmbiguousError
		if !errors.As(err, &amb) || len(amb.Candidates) != count {
			t.Errorf("%q must be ambiguous over %d definitions: %v %v", input, count, n, err)
		}
	}
}

func TestResolveMissingIdentifierIsNotFound(t *testing.T) {
	nodes := []schema.Node{def("m.ts::addTwo", "addTwo", "function")}
	for _, input := range []string{"addTwoo", "Nope.addTwoX", "add_one"} {
		n, via, err := ResolveVia(nodes, input)
		var nf *NotFoundError
		if !errors.As(err, &nf) || n != nil {
			t.Errorf("%q = %v via %q err %v, want not found", input, n, via, err)
			continue
		}
		first, _, _ := strings.Cut(err.Error(), "\n")
		if !strings.HasPrefix(first, "no node matching") {
			t.Errorf("first line = %q", first)
		}
	}
	_, _, err := ResolveVia(nodes, "addTwoo")
	var nf *NotFoundError
	if !errors.As(err, &nf) || len(nf.Candidates) != 1 || nf.Candidates[0].ID != "m.ts::addTwo" {
		t.Errorf("candidates = %+v", nf)
	}
	// Nothing truly similar: just "not found", and no doc headings.
	docs := append(nodes, schema.Node{ID: "R.md#add", Label: "Add a known language", Kind: "section"})
	if _, _, err := ResolveVia(docs, "addOne"); err == nil || err.Error() != `no node matching "addOne": not found` {
		t.Errorf("addOne = %v", err)
	}
	// A phrase is a search, not a name: fuzzy still answers it.
	if n, via, err := ResolveVia(nodes, "add two"); err != nil || via != "fuzzy" || n.ID != "m.ts::addTwo" {
		t.Errorf("phrase: %v %q %v", n, via, err)
	}
}
