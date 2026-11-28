package compress

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// NDJSON preview (ADR 2026-11-28-json-outline-wider). When 90% or more of the
// non-blank lines are each one JSON object (logs, jq -c, docker events), the
// generic preview is replaced by: the union of top-level keys with their types
// and how many records carry each, the first 3 and last 3 records verbatim,
// and every error-ish record (level error/warn, an "error" key, status >= 400)
// with its original line number, all inside the line budget. Deterministic:
// keys print in first-seen order; one pass; no per-record allocation of maps.
const (
	ndMinRecords = 3  // fewer records than this is not worth a schema
	ndMaxKeys    = 25 // key lines shown
	ndEnds       = 3  // records shown at each end
)

type ndKey struct {
	name  string
	count int
	kinds uint8 // bit per json kind
}

var ndKinds = []string{"string", "number", "boolean", "null", "object", "array"}

func kindBit(c byte) uint8 {
	switch c {
	case '"':
		return 1
	case 't', 'f':
		return 4
	case 'n':
		return 8
	case '{':
		return 16
	case '[':
		return 32
	}
	return 2
}

// skipString returns the index just past the JSON string starting at s[i] == '"'.
func skipString(s string, i int) int {
	for i++; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(s)
}

// skipValue returns the index just past the (already validated) value at s[i].
func skipValue(s string, i int) int {
	switch s[i] {
	case '"':
		return skipString(s, i)
	case '{', '[':
		depth := 0
		for ; i < len(s); i++ {
			switch s[i] {
			case '"':
				i = skipString(s, i) - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
		}
		return len(s)
	}
	for ; i < len(s); i++ {
		switch s[i] {
		case ',', '}', ']', ' ', '\t', '\r', '\n':
			return i
		}
	}
	return i
}

func skipWS(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return i
}

// topFields calls fn for each top-level (key, value) of a VALID JSON object.
func topFields(s string, fn func(key, val string)) {
	i := skipWS(s, 1)
	for i < len(s) && s[i] == '"' {
		e := skipString(s, i)
		key := s[i+1 : e-1]
		if strings.IndexByte(key, '\\') >= 0 {
			var k string
			if json.Unmarshal([]byte(s[i:e]), &k) == nil {
				key = k
			}
		}
		i = skipWS(s, skipWS(s, e)+1) // past ':'
		v := skipValue(s, i)
		fn(key, s[i:v])
		i = skipWS(s, v)
		if i < len(s) && s[i] == ',' {
			i = skipWS(s, i+1)
		}
	}
}

var ndLevels = map[string]bool{"error": true, "err": true, "warn": true, "warning": true, "fatal": true,
	"critical": true, "crit": true, "panic": true, "alert": true, "emerg": true, "emergency": true}

// errorish reports whether one top-level field marks its record as an error
// or warning: level/severity error|warn|fatal…, a non-empty "error"/"err",
// or an HTTP status >= 400.
func errorish(key, val string) bool {
	switch strings.ToLower(key) {
	case "level", "severity", "lvl", "loglevel", "log_level":
		if len(val) > 1 && val[0] == '"' {
			return ndLevels[strings.ToLower(strings.Trim(val, "\""))]
		}
	case "error", "err":
		switch val {
		case "null", "false", "\"\"", "{}", "[]":
			return false
		}
		return true
	case "status", "status_code", "statuscode", "http_status", "httpstatus":
		n, err := strconv.Atoi(strings.Trim(val, "\""))
		return err == nil && n >= 400 && n < 600
	}
	return false
}

// ndjsonPreview renders the NDJSON preview, or ok=false when lines are not
// NDJSON (under 90% objects, or too few records).
func ndjsonPreview(lines []string, lineBytes, maxLines int) (preview string, firstErr int, ok bool) {
	nonblank := 0
	first := -1
	for i, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			nonblank++
			if first < 0 {
				first = i
			}
		}
	}
	if nonblank < ndMinRecords || strings.TrimSpace(lines[first])[0] != '{' {
		return "", 0, false
	}
	idx := map[string]int{}
	var keys []ndKey
	var recs, errs []int // line indexes
	bad, firstBad := 0, -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if t[0] != '{' || !json.Valid([]byte(t)) {
			bad++
			if firstBad < 0 {
				firstBad = i
			}
			if bad*10 > nonblank {
				return "", 0, false
			}
			continue
		}
		recs = append(recs, i)
		hit := false
		topFields(t, func(k, v string) {
			j, seen := idx[k]
			if !seen {
				j = len(keys)
				idx[k] = j
				keys = append(keys, ndKey{name: k})
			}
			keys[j].count++
			if len(v) > 0 {
				keys[j].kinds |= kindBit(v[0])
			}
			if !hit && errorish(k, v) {
				hit = true
			}
		})
		if hit {
			errs = append(errs, i)
		}
	}
	if len(recs) < ndMinRecords {
		return "", 0, false
	}
	var b strings.Builder
	used := 0
	line := func(s string) { b.WriteString(s); used++ }
	rec := func(i int) { line(fmtLine(i+1, clip(strings.TrimRight(lines[i], "\r"), lineBytes))) }
	head := fmt.Sprintf("NDJSON: %d records", len(recs))
	if bad > 0 {
		head += fmt.Sprintf(", %d non-JSON lines (first at L%d)", bad, firstBad+1)
	}
	line(head + fmt.Sprintf(", %d error-ish (level error/warn, an \"error\" key, or status >= 400)\n", len(errs)))
	line(fmt.Sprintf("keys (%d, union in first-seen order: type, records with it):\n", len(keys)))
	for k, kk := range keys {
		if k == ndMaxKeys {
			line(fmt.Sprintf("  … +%d more keys\n", len(keys)-ndMaxKeys))
			break
		}
		var ts []string
		for bit, n := range ndKinds {
			if kk.kinds&(1<<bit) != 0 {
				ts = append(ts, n)
			}
		}
		line(fmt.Sprintf("  %s: %s (%d/%d)\n", kk.name, strings.Join(ts, "|"), kk.count, len(recs)))
	}
	shown := map[int]bool{}
	line("first records:\n")
	for _, i := range recs[:min(ndEnds, len(recs))] {
		rec(i)
		shown[i] = true
	}
	if tail := recs[max(len(recs)-ndEnds, min(ndEnds, len(recs))):]; len(tail) > 0 {
		line("last records:\n")
		for _, i := range tail {
			rec(i)
			shown[i] = true
		}
	}
	firstErr = -1
	if len(errs) > 0 {
		firstErr = errs[0] + 1
		line("error-ish records:\n")
		room := max(maxLines-used-1, 0) // keep one line for the "more" marker
		n := 0
		for _, i := range errs {
			if n == room {
				break
			}
			if !shown[i] { // already printed among the first/last records
				rec(i)
			}
			n++
		}
		if rest := len(errs) - n; rest > 0 {
			line(fmt.Sprintf("  … %d more error-ish records, L%d to L%d (read-lines on the original)\n", rest, errs[n]+1, errs[len(errs)-1]+1))
		}
	}
	return b.String(), firstErr, true
}
