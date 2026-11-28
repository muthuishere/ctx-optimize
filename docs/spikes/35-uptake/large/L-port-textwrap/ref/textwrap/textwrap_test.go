package textwrap

import (
	"reflect"
	"testing"
)

func TestWrapCases(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		width int
		want  []string
	}{
		{"empty", "", 10, nil},
		{"spaces only", "     ", 10, nil},
		{"fits", "hello world", 20, []string{"hello world"}},
		{"simple", "the quick brown fox jumps", 10, []string{"the quick", "brown fox", "jumps"}},
		{"long word", "abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"long word after text", "ab abcdefghij", 5, []string{"ab ab", "cdefg", "hij"}},
		{"hyphen break", "well-known fact", 8, []string{"well-", "known", "fact"}},
		{"hyphen long", "state-of-the-art design", 12, []string{"state-of-", "the-art", "design"}},
		{"tabs", "a\tb", 20, []string{"a       b"}},
		{"newlines collapse to space", "a\nb\n\nc", 20, []string{"a b  c"}},
		{"em dash", "foo--bar baz", 5, []string{"foo--", "bar", "baz"}},
		{"leading space kept first line", "  hi there", 20, []string{"  hi there"}},
		{"unicode", "café über naïve", 6, []string{"café", "über", "naïve"}},
		{"width one", "abc", 1, []string{"a", "b", "c"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Wrap(c.text, c.width)
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Wrap(%q,%d) = %q, want %q", c.text, c.width, got, c.want)
			}
		})
	}
}

func TestFill(t *testing.T) {
	if got := Fill("one two three four", 9); got != "one two\nthree\nfour" {
		t.Fatalf("got %q", got)
	}
	if got := Fill("", 5); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestSplitChunks(t *testing.T) {
	got := splitHyphen("Look, goof-ball -- use the -b option!")
	want := []string{"Look,", " ", "goof-", "ball", " ", "--", " ", "use", " ", "the", " ", "-b", " ", "option!"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := splitSimple("a  b"); !reflect.DeepEqual(got, []string{"a", "  ", "b"}) {
		t.Fatalf("simple: %q", got)
	}
}

func TestDedent(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"  a\n  b", "a\nb"},
		{"  a\n    b\n  c", "a\n  b\nc"},
		{"  a\n\n  b", "a\n\nb"},
		{"  a\n   \n  b", "a\n\nb"},
		{"\ta\n\tb", "a\nb"},
		{"  a\n\tb", "  a\n\tb"},
		{"a\n  b", "a\n  b"},
		{"    \n", "\n"},
	}
	for _, c := range cases {
		if got := Dedent(c.in); got != c.want {
			t.Errorf("Dedent(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestIndent(t *testing.T) {
	cases := []struct{ in, prefix, want string }{
		{"", "> ", ""},
		{"a\nb", "> ", "> a\n> b"},
		{"a\n\nb\n", "> ", "> a\n\n> b\n"},
		{"a\n   \nb", "# ", "# a\n   \n# b"},
		{"a\r\nb", "-", "-a\r\n-b"},
		{"a\rb", "-", "-a\r-b"},
	}
	for _, c := range cases {
		if got := Indent(c.in, c.prefix); got != c.want {
			t.Errorf("Indent(%q,%q) = %q, want %q", c.in, c.prefix, got, c.want)
		}
	}
}

func TestShorten(t *testing.T) {
	cases := []struct {
		text, ph string
		width    int
		want     string
	}{
		{"Hello  world!", " [...]", 12, "Hello world!"},
		{"Hello  world!", " [...]", 11, "Hello [...]"},
		{"  a b c d e f g  ", " [...]", 8, "a [...]"},
		{"abcdefghijklmnopqrstuvwxyz", "...", 10, "..."},
		{"one two three four five", "...", 13, "one two..."},
		{"", " [...]", 10, ""},
	}
	for _, c := range cases {
		if got := Shorten(c.text, c.width, c.ph); got != c.want {
			t.Errorf("Shorten(%q,%d,%q) = %q, want %q", c.text, c.width, c.ph, got, c.want)
		}
	}
}

func TestExpandTabsStr(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a\tb", "a       b"},
		{"\t", "        "},
		{"abcdefgh\tx", "abcdefgh        x"},
		{"a\nb\tc", "a\nb       c"},
		{"a\rb\tc", "a\rb       c"},
	}
	for _, c := range cases {
		if got := expandTabsStr(c.in, 8); got != c.want {
			t.Errorf("expandTabsStr(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSplitLinesKeep(t *testing.T) {
	got := splitLinesKeep("a\nb\r\nc\rd")
	want := []string{"a\n", "b\r\n", "c\r", "d"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	if len(splitLinesKeep("")) != 0 {
		t.Fatal("empty input must give no lines")
	}
}
