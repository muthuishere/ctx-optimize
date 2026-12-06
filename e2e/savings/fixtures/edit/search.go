package edit

import "strings"

// Match reports whether text contains the query, ignoring case and padding.
func Match(text, query string) bool {
	return strings.Contains(Normalize(text), Normalize(query))
}
