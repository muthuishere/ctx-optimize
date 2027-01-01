// Package termindex is the word index behind `query` (ADR
// 2026-12-25-fast-update): which nodes carry which word, so a question reads the
// few nodes that can answer it instead of the whole graph.
//
// It holds facts only, and no ranking: package query owns the scoring, and its
// indexed answer must be byte-identical to the full scan. The word rules
// (Tokenize and the per-node flags) live here because the writer and the ranker
// must never disagree about them.
package termindex

import (
	"path/filepath"
	"regexp"
	"strings"
)

var tokenRe = regexp.MustCompile(`[A-Za-z0-9]+`)

// Tokenize lower-cases and splits camelCase/snake_case — code identifiers are
// the corpus, so "BlkMqSubmitBio" must match "submit bio" and "HTTPServer"
// must yield both "http" and "server" (acronym runs stay whole).
func Tokenize(s string) []string {
	// Boundary before an uppercase rune when the previous rune is not
	// uppercase, or when it starts a new word after an acronym run
	// (…P│Server). ASCII scan is fine — identifiers are the corpus.
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' && i > 0 {
			prevUpper := s[i-1] >= 'A' && s[i-1] <= 'Z'
			nextLower := i+1 < len(s) && s[i+1] >= 'a' && s[i+1] <= 'z'
			if !prevUpper || nextLower {
				sb.WriteByte(' ')
			}
		}
		sb.WriteByte(c)
	}
	var out []string
	for _, m := range tokenRe.FindAllString(strings.ToLower(sb.String()), -1) {
		if len(m) > 1 { // single chars are noise
			out = append(out, m)
		}
	}
	return out
}

// CallableKind marks kinds whose dotted labels are real symbols, not child
// declarations of a parent scope.
//
// `port` belongs here for exactly that reason: a boundary identifier is
// `api.openai.com` or `CONFIG_ENCRYPTION_KEY` — a whole external NAME, never a
// child of a parent scope. Omitting it meant every hostname (dots are what a
// hostname IS) took scoreNode's 5x child-declaration downrank, so a partial
// query like "openai" returned nine hits with the host among none of them. The
// exact-match tier (ADR 14 D1) rescued verbatim queries; this rescues the
// partial ones the tier cannot see.
var CallableKind = map[string]bool{
	"function": true, "method": true, "class": true, "interface": true,
	"file": true, "module": true, "table": true, "document": true,
	"section": true, "topic": true, "port": true,
}

// IsTestSource marks nodes whose source file is test-only, across the six
// bench languages: tests/ dirs, test_*.py, *_test.go, *.spec.ts, *.test.ts,
// *Test.java / *Tests.cs.
func IsTestSource(src string) bool {
	if src == "" {
		return false
	}
	s := strings.ToLower(filepath.ToSlash(src))
	if strings.HasPrefix(s, "tests/") || strings.Contains(s, "/tests/") ||
		strings.HasPrefix(s, "test/") || strings.Contains(s, "/test/") {
		return true
	}
	base := s[strings.LastIndexByte(s, '/')+1:]
	if strings.HasPrefix(base, "test_") || strings.Contains(base, ".spec.") || strings.Contains(base, ".test.") {
		return true
	}
	if strings.HasSuffix(strings.TrimSuffix(base, filepath.Ext(base)), "_test") || strings.HasSuffix(base, "_tests.blood") {
		return true
	}
	// Java/C# convention is a CamelCase class ending in Test/Tests
	// (FooTest.java) — match on the ORIGINAL case so "attest.cs" stays clean.
	orig := filepath.ToSlash(src)
	origBase := orig[strings.LastIndexByte(orig, '/')+1:]
	origStem := strings.TrimSuffix(origBase, filepath.Ext(origBase))
	if strings.HasSuffix(base, ".java") || strings.HasSuffix(base, ".cs") {
		return strings.HasSuffix(origStem, "Test") || strings.HasSuffix(origStem, "Tests")
	}
	return false
}

// DeclKinds are the kinds that DEFINE a symbol: what the code producer emits for
// a declaration. Everything else in the graph mentions, configures or points at
// a name without being it.
var DeclKinds = map[string]bool{
	"function": true, "method": true, "class": true, "type": true,
	"interface": true, "struct": true, "enum": true, "trait": true,
	"file": true,
}

// Per-node facts the ranking adjusts a score by.
const (
	FlagModuleStub byte = 1 << iota // id starts module://
	FlagTest                        // source is a test file
	FlagProse                       // a document or a section of one
	FlagChild                       // dotted label of a kind that is not a symbol
	FlagPath                        // source is a repo path, so a module prefix applies to it
)

// Flags computes a node's ranking facts.
func Flags(id, label, kind, source string) byte {
	var f byte
	if strings.HasPrefix(id, "module://") {
		f |= FlagModuleStub
	}
	if IsTestSource(source) {
		f |= FlagTest
	}
	if kind == "section" || kind == "document" {
		f |= FlagProse
	}
	if strings.ContainsRune(label, '.') && !CallableKind[kind] {
		f |= FlagChild
	}
	if source != "" && !strings.Contains(source, "://") {
		f |= FlagPath
	}
	return f
}
