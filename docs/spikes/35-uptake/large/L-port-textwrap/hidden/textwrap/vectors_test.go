package textwrap_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"fx/textwrap"
)

type vectors struct {
	Wrap []struct {
		Text  string   `json:"text"`
		Width int      `json:"width"`
		Want  []string `json:"want"`
	} `json:"wrap"`
	Fill []struct {
		Text  string `json:"text"`
		Width int    `json:"width"`
		Want  string `json:"want"`
	} `json:"fill"`
	Dedent []struct {
		Text string `json:"text"`
		Want string `json:"want"`
	} `json:"dedent"`
	Indent []struct {
		Text   string `json:"text"`
		Prefix string `json:"prefix"`
		Want   string `json:"want"`
	} `json:"indent"`
	Shorten []struct {
		Text        string `json:"text"`
		Width       int    `json:"width"`
		Placeholder string `json:"placeholder"`
		Want        string `json:"want"`
	} `json:"shorten"`
}

func load(t *testing.T) vectors {
	b, err := os.ReadFile("vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVectorsWrap(t *testing.T) {
	for i, c := range load(t).Wrap {
		got := textwrap.Wrap(c.Text, c.Width)
		if len(got) == 0 && len(c.Want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.Want) {
			t.Errorf("wrap #%d (%q, %d): got %q want %q", i, c.Text, c.Width, got, c.Want)
		}
	}
}

func TestVectorsFill(t *testing.T) {
	for i, c := range load(t).Fill {
		if got := textwrap.Fill(c.Text, c.Width); got != c.Want {
			t.Errorf("fill #%d (%q, %d): got %q want %q", i, c.Text, c.Width, got, c.Want)
		}
	}
}

func TestVectorsDedent(t *testing.T) {
	for i, c := range load(t).Dedent {
		if got := textwrap.Dedent(c.Text); got != c.Want {
			t.Errorf("dedent #%d (%q): got %q want %q", i, c.Text, got, c.Want)
		}
	}
}

func TestVectorsIndent(t *testing.T) {
	for i, c := range load(t).Indent {
		if got := textwrap.Indent(c.Text, c.Prefix); got != c.Want {
			t.Errorf("indent #%d (%q, %q): got %q want %q", i, c.Text, c.Prefix, got, c.Want)
		}
	}
}

func TestVectorsShorten(t *testing.T) {
	for i, c := range load(t).Shorten {
		if got := textwrap.Shorten(c.Text, c.Width, c.Placeholder); got != c.Want {
			t.Errorf("shorten #%d (%q, %d, %q): got %q want %q", i, c.Text, c.Width, c.Placeholder, got, c.Want)
		}
	}
}
