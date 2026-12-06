package edit

import "strings"

// Normalize trims s and lower-cases it.
func Normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
