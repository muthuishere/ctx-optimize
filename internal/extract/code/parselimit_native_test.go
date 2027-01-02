//go:build nativets && cgo

package code

import (
	"context"
	"strings"
	"testing"
)

// hostileCPP is nested templates: a few hundred kilobytes that make the parser
// ask for hundreds of megabytes.
func hostileCPP(n int) []byte {
	return []byte("A" + strings.Repeat("<A", n) + strings.Repeat(">", n) + " x;\n")
}

// What was read under one engine or limit is not read back under another.
func TestParseCacheKeyNamesTheLimit(t *testing.T) {
	sig := func(mb string) hash {
		t.Setenv(LimitEnv, mb)
		h, err := cacheSig(nil, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	if sig("100") == sig("200") || sig("100") != sig("100") {
		t.Fatal("the cache key does not follow the parse limit")
	}
}

func TestParseOverTheLimitIsRefused(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_PARSE_MAX_MB", "1")
	ctx := context.Background()
	eng, err := NewEngine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close(ctx)
	inst, err := eng.NewInstance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(ctx)
	cpp := LangForFile("a.cpp")
	_, err = inst.Parse(ctx, cpp.ID, hostileCPP(20000))
	if err == nil || err.Error() != "needs more than 1 MB to parse" {
		t.Fatalf("err = %v, want the file refused", err)
	}
	// The next file parses as usual.
	if nodes, err := inst.Parse(ctx, cpp.ID, []byte("int main() { return 0; }\n")); err != nil || len(nodes) == 0 {
		t.Fatalf("after a refusal: %d nodes, %v", len(nodes), err)
	}
}
