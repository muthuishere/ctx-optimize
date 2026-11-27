package compress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// JSON-aware preview (ADR 54 s5). A result that is one whole JSON document on
// at most three lines (minified API output, an MCP payload) has no useful line
// structure: the generic preview would show its clipped first line. Instead:
// the key outline to depth 3 with types, array lengths, the first 3 items of
// each top-level array, and a pretty-printed sidecar (2-space indent, keys in
// their original order, every byte of every value preserved) so read-lines can
// reach the middle of a 10 MB one-line document. Deterministic, stdlib only.
const (
	jsonDepth    = 3  // outline depth
	jsonItems    = 3  // sample items per top-level array
	jsonMaxArrs  = 5  // top-level arrays sampled
	jsonMaxLines = 40 // outline lines
	jsonMaxKeys  = 12 // keys named in one object summary
)

// jsonCandidate reports whether text is one JSON object/array document on at
// most three lines, and returns it trimmed.
func jsonCandidate(text string) (string, bool) {
	t := strings.TrimSpace(text)
	if len(t) < 2 || (t[0] != '{' && t[0] != '[') || strings.Count(t, "\n") > 2 {
		return "", false
	}
	if !json.Valid([]byte(t)) {
		return "", false
	}
	return t, true
}

func rawKind(r json.RawMessage) string {
	r = bytes.TrimSpace(r)
	if len(r) == 0 {
		return "null"
	}
	switch r[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

// objectFields lists an object's (key, raw value) pairs in document order.
func objectFields(r json.RawMessage) (keys []string, vals []json.RawMessage) {
	dec := json.NewDecoder(bytes.NewReader(r))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return
		}
		var v json.RawMessage
		if dec.Decode(&v) != nil {
			return
		}
		keys = append(keys, fmt.Sprint(kt))
		vals = append(vals, v)
	}
	return
}

// arrayItems returns an array's element count and its first n elements.
func arrayItems(r json.RawMessage, n int) (count int, first []json.RawMessage) {
	dec := json.NewDecoder(bytes.NewReader(r))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return
	}
	for dec.More() {
		var v json.RawMessage
		if dec.Decode(&v) != nil {
			return
		}
		if count < n {
			first = append(first, v)
		}
		count++
	}
	return
}

// summary is the one-phrase type of a value: object{a, b}, array[3] of number.
func summary(r json.RawMessage) string {
	switch rawKind(r) {
	case "object":
		keys, vals := objectFields(r)
		var parts []string
		for i, k := range keys {
			if i == jsonMaxKeys {
				parts = append(parts, fmt.Sprintf("+%d more", len(keys)-jsonMaxKeys))
				break
			}
			parts = append(parts, k+": "+rawKind(vals[i]))
		}
		return "object{" + strings.Join(parts, ", ") + "}"
	case "array":
		n, first := arrayItems(r, 1)
		if n == 0 {
			return "array[0]"
		}
		return fmt.Sprintf("array[%d] of %s", n, shortType(first[0]))
	}
	return rawKind(r)
}

// shortType names an element type; an object element lists its keys.
func shortType(r json.RawMessage) string {
	if rawKind(r) != "object" {
		return rawKind(r)
	}
	keys, _ := objectFields(r)
	if len(keys) > jsonMaxKeys {
		keys = append(keys[:jsonMaxKeys:jsonMaxKeys], "…")
	}
	return "object{" + strings.Join(keys, ", ") + "}"
}

// jsonPreview renders the outline for a whole JSON document and returns the
// pretty-printed copy. ok is false when it cannot render (caller falls back).
func jsonPreview(doc string, lineBytes int) (outline, pretty string, ok bool) {
	var pb bytes.Buffer
	if err := json.Indent(&pb, []byte(doc), "", "  "); err != nil {
		return "", "", false
	}
	pretty = pb.String() + "\n"
	root := json.RawMessage(doc)
	var lines []string
	add := func(s string) {
		if len(lines) < jsonMaxLines {
			lines = append(lines, s)
		} else if len(lines) == jsonMaxLines {
			lines = append(lines, "  …")
		}
	}
	var walk func(path string, r json.RawMessage, depth int)
	walk = func(path string, r json.RawMessage, depth int) {
		add("  " + path + ": " + summary(r))
		if depth >= jsonDepth || rawKind(r) != "object" {
			return
		}
		keys, vals := objectFields(r)
		for i, k := range keys {
			walk(path+"."+k, vals[i], depth+1)
		}
	}
	var samples []string
	sample := func(label string, arr json.RawMessage) {
		_, first := arrayItems(arr, jsonItems)
		for i, it := range first {
			var cb bytes.Buffer
			_ = json.Compact(&cb, it)
			samples = append(samples, fmt.Sprintf("  %s[%d] %s", label, i, clip(cb.String(), lineBytes)))
		}
	}
	var head string
	switch rawKind(root) {
	case "array":
		n, _ := arrayItems(root, 0)
		head = fmt.Sprintf("JSON array, %d items, %d bytes", n, len(doc))
		add("  [] : " + summary(root))
		if n > 0 {
			_, first := arrayItems(root, 1)
			if rawKind(first[0]) == "object" {
				keys, vals := objectFields(first[0])
				for i, k := range keys {
					walk("[]."+k, vals[i], 2)
				}
			}
		}
		sample("", root)
	default:
		keys, vals := objectFields(root)
		head = fmt.Sprintf("JSON object, %d keys, %d bytes", len(keys), len(doc))
		arrs := 0
		for i, k := range keys {
			walk(k, vals[i], 1)
			if rawKind(vals[i]) == "array" && arrs < jsonMaxArrs {
				arrs++
				sample(k, vals[i])
			}
		}
	}
	var b strings.Builder
	b.WriteString(head + " (outline to depth 3; sample = first 3 items of each top-level array)\n")
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	if len(samples) > 0 {
		b.WriteString("sample:\n")
		for _, s := range samples {
			b.WriteString(s + "\n")
		}
	}
	return b.String(), pretty, true
}
