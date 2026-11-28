package slug

import "testing"

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Hello World":        "hello-world",
		"  Trim  me  ":       "trim-me",
		"a--b__c":            "a-b-c",
		"Go 1.21 Released!":  "go-1-21-released",
		"":                   "",
		"---":                "",
		"UPPER lower 42":     "upper-lower-42",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNoLeadingOrTrailingDash(t *testing.T) {
	if got := Slugify("!hi!"); got != "hi" {
		t.Fatalf("got %q", got)
	}
}
