package edit

import "testing"

func TestNormalize(t *testing.T) {
	if got := Normalize("  Ab "); got != "ab" {
		t.Fatalf("got %q", got)
	}
	if got := Normalize("X"); got != "x" {
		t.Fatalf("got %q", got)
	}
}
