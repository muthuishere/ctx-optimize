package edit

import "strings"

// Report collects titles.
type Report struct{ titles []string }

// Add stores a normalised title.
func (r *Report) Add(title string) {
	r.titles = append(r.titles, Normalize(title))
}

// Has reports whether title was added.
func (r *Report) Has(title string) bool {
	want := Normalize(title)
	for _, t := range r.titles {
		if t == want {
			return true
		}
	}
	return false
}

// Join returns the titles joined by sep.
func (r *Report) Join(sep string) string {
	return strings.Join(r.titles, Normalize(sep))
}
