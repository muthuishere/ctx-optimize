package textutil

import "testing"

func TestSlugify(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"simple", "Hello, World!", "hello-world"},
		{"only separators", "  --  ", ""},
		{"multiple spaces", "a  b", "a-b"},
		{"digits", "Go 1.27", "go-1-27"},
		{"unicode", "Ünï Çode", "ünï-çode"},
		{"underscore is separator", "x_y", "x-y"},
		{"leading and trailing", "!!hi!!", "hi"},
		{"already slug", "already-a-slug", "already-a-slug"},
		{"single char", "Z", "z"},
		{"cjk", "日本 語", "日本-語"},
		{"tabs and newlines", "a\tb\nc", "a-b-c"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Slugify(tc.in); got != tc.want {
				t.Errorf("Slugify(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSlugifyIdempotent(t *testing.T) {
	for _, in := range []string{"Hello, World!", "a  b", "Go 1.27", "", "--x--"} {
		once := Slugify(in)
		if twice := Slugify(once); twice != once {
			t.Errorf("Slugify not idempotent for %q: %q then %q", in, once, twice)
		}
	}
}

func TestWordCount(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{"empty", "", 0},
		{"blank", "   ", 0},
		{"one", "one", 1},
		{"mixed whitespace", " a  b\tc\n", 3},
		{"unicode", "héllo wörld", 2},
		{"punctuation counts", "a - b", 3},
		{"newlines only", "\n\n", 0},
		{"long", "the quick brown fox jumps over the lazy dog", 9},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := WordCount(tc.in); got != tc.want {
				t.Errorf("WordCount(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		n      int
		suffix string
		want   string
	}{
		{"fits exactly", "hello", 5, "...", "hello"},
		{"shorter than n", "abc", 10, "..", "abc"},
		{"truncated with suffix", "hello world", 8, "...", "hello..."},
		{"n equals suffix length", "hello", 3, "...", "..."},
		{"n below suffix length", "hello", 2, "...", ".."},
		{"n zero", "hello", 0, "...", ""},
		{"n negative", "hello", -1, "...", ""},
		{"empty suffix", "hello", 4, "", "hell"},
		{"unicode input", "héllo wörld", 7, "…", "héllo …"},
		{"cjk input", "日本語テキスト", 4, "…", "日本語…"},
		{"empty input zero n", "", 0, "x", ""},
		{"empty input", "", 5, "x", ""},
		{"one over", "abcdef", 5, "-", "abcd-"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Truncate(tc.in, tc.n, tc.suffix)
			if got != tc.want {
				t.Errorf("Truncate(%q, %d, %q) = %q, want %q", tc.in, tc.n, tc.suffix, got, tc.want)
			}
		})
	}
}

func TestTruncateNeverExceedsN(t *testing.T) {
	for n := 0; n <= 12; n++ {
		got := []rune(Truncate("héllo wörld, ünïcode", n, "…"))
		if len(got) > n {
			t.Errorf("Truncate with n=%d returned %d runes", n, len(got))
		}
	}
}

func TestTitleCase(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"lower", "hello world", "Hello World"},
		{"mixed case", "HELLO wORLD", "Hello World"},
		{"preserves space runs", "  a  b ", "  A  B "},
		{"unicode", "élan vital", "Élan Vital"},
		{"apostrophe", "o'neil", "O'neil"},
		{"hyphen not a boundary", "a-b", "A-b"},
		{"single letter", "x", "X"},
		{"digits first", "1st place", "1st Place"},
		{"only spaces", "   ", "   "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := TitleCase(tc.in); got != tc.want {
				t.Errorf("TitleCase(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestReverse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"single", "a", "a"},
		{"two", "ab", "ba"},
		{"ascii", "abc", "cba"},
		{"odd length", "abcde", "edcba"},
		{"accents", "héllo", "olléh"},
		{"cjk", "日本語", "語本日"},
		{"spaces", "a b", "b a"},
		{"emoji rune", "a😀b", "b😀a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Reverse(tc.in); got != tc.want {
				t.Errorf("Reverse(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestReverseTwiceIsIdentity(t *testing.T) {
	for _, in := range []string{"", "x", "héllo wörld", "日本語", "a😀b"} {
		if got := Reverse(Reverse(in)); got != in {
			t.Errorf("Reverse(Reverse(%q)) = %q", in, got)
		}
	}
}

func TestIsPalindrome(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", true},
		{"no letters", "!!!", true},
		{"single", "a", true},
		{"two different", "ab", false},
		{"two same", "aa", true},
		{"sentence", "A man, a plan, a canal: Panama", true},
		{"question", "Was it a car or a cat I saw?", true},
		{"digits yes", "12321", true},
		{"digits no", "1231", false},
		{"spaced", "ab ba", true},
		{"almost", "abcb", false},
		{"accented", "été", true},
		{"first last differ", "abca", false},
		{"mixed digits letters", "a1b1a", true},
		{"case only", "Aa", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPalindrome(tc.in); got != tc.want {
				t.Errorf("IsPalindrome(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestCamelToSnake(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"single lower", "a", "a"},
		{"single upper", "A", "a"},
		{"simple", "helloWorld", "hello_world"},
		{"leading upper", "HelloWorld", "hello_world"},
		{"only first upper", "Hello", "hello"},
		{"acronym then word", "HTTPServer", "http_server"},
		{"trailing acronym", "helloWorldHTTP", "hello_world_http"},
		{"already snake", "already_snake", "already_snake"},
		{"digit before upper", "version2Update", "version2_update"},
		{"all caps", "ID", "id"},
		{"mixed acronym", "getHTTPResponseCode", "get_http_response_code"},
		{"two chars", "aB", "a_b"},
		{"digit then upper", "A1B", "a1_b"},
		{"unicode", "ÉcoleNormale", "école_normale"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CamelToSnake(tc.in); got != tc.want {
				t.Errorf("CamelToSnake(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSnakeToCamel(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"only underscores", "___", ""},
		{"single word", "single", "single"},
		{"simple", "hello_world", "helloWorld"},
		{"leading underscore", "_leading", "leading"},
		{"trailing underscore", "trailing_", "trailing"},
		{"double underscore", "a__b", "aB"},
		{"upper input", "ALL_CAPS", "allCaps"},
		{"three words", "http_server_id", "httpServerId"},
		{"digits", "v2_update", "v2Update"},
		{"unicode", "été_chaud", "étéChaud"},
		{"single letters", "a_b_c", "aBC"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SnakeToCamel(tc.in); got != tc.want {
				t.Errorf("SnakeToCamel(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSnakeCamelRoundTrip(t *testing.T) {
	for _, in := range []string{"helloWorld", "httpServerId", "a", "fooBarBaz"} {
		if got := SnakeToCamel(CamelToSnake(in)); got != in {
			t.Errorf("round trip of %q gave %q", in, got)
		}
	}
}

func TestWrapLines(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{"empty", "", 5, ""},
		{"blank", "   ", 5, ""},
		{"fits one line", "one two three", 100, "one two three"},
		{"exact boundary fits", "the quick brown fox", 9, "the quick\nbrown fox"},
		{"wider boundary", "the quick brown fox", 10, "the quick\nbrown fox"},
		{"narrow", "the quick brown fox", 8, "the\nquick\nbrown\nfox"},
		{"width zero unchanged", "a b", 0, "a b"},
		{"width negative unchanged", "a b", -3, "a b"},
		{"width zero single word", "abc", 0, "abc"},
		{"long word kept whole", "extraordinarily long", 5, "extraordinarily\nlong"},
		{"unicode counts runes", "héllo wörld", 5, "héllo\nwörld"},
		{"unicode fits", "héllo wörld", 11, "héllo wörld"},
		{"whitespace normalised", "a  b\n c", 3, "a b\nc"},
		{"cjk", "日本 語", 2, "日本\n語"},
		{"width one", "a b c", 1, "a\nb\nc"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := WrapLines(tc.in, tc.width); got != tc.want {
				t.Errorf("WrapLines(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
			}
		})
	}
}

func TestWrapLinesRespectsWidth(t *testing.T) {
	text := "the quick brown fox jumps over the lazy dog and keeps running far away"
	for width := 7; width <= 30; width++ {
		out := WrapLines(text, width)
		line := 0
		for _, r := range out + "\n" {
			if r == '\n' {
				if line > width {
					t.Errorf("width %d: line of %d runes in %q", width, line, out)
				}
				line = 0
				continue
			}
			line++
		}
	}
}

func TestPadCenter(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{"even padding", "ab", 6, "  ab  "},
		{"odd padding extra right", "ab", 5, " ab  "},
		{"exact width", "abc", 3, "abc"},
		{"wider than width", "abcd", 2, "abcd"},
		{"empty input", "", 3, "   "},
		{"empty zero width", "", 0, ""},
		{"unicode counts runes", "日本", 6, "  日本  "},
		{"zero width", "x", 0, "x"},
		{"one extra", "x", 2, "x "},
		{"two extra", "x", 3, " x "},
		{"negative width", "x", -4, "x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := PadCenter(tc.in, tc.width); got != tc.want {
				t.Errorf("PadCenter(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
			}
		})
	}
}

func TestLevenshtein(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want int
	}{
		{"both empty", "", "", 0},
		{"a empty", "", "abcd", 4},
		{"b empty", "abc", "", 3},
		{"identical", "same", "same", 0},
		{"one substitution", "abc", "abd", 1},
		{"single chars", "a", "b", 1},
		{"classic kitten", "kitten", "sitting", 3},
		{"flaw lawn", "flaw", "lawn", 2},
		{"saturday sunday", "saturday", "sunday", 3},
		{"transposition costs two", "ab", "ba", 2},
		{"intention execution", "intention", "execution", 5},
		{"unicode substitution", "héllo", "hello", 1},
		{"cjk deletion", "日本語", "日本", 1},
		{"insertion", "cat", "cats", 1},
		{"prefix", "abc", "abcdef", 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Levenshtein(tc.a, tc.b); got != tc.want {
				t.Errorf("Levenshtein(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
			if got := Levenshtein(tc.b, tc.a); got != tc.want {
				t.Errorf("Levenshtein(%q, %q) = %d, want %d (symmetry)", tc.b, tc.a, got, tc.want)
			}
		})
	}
}

func TestLevenshteinTriangle(t *testing.T) {
	words := []string{"", "a", "ab", "kitten", "sitting", "mitten", "héllo"}
	for _, a := range words {
		for _, b := range words {
			for _, c := range words {
				if Levenshtein(a, c) > Levenshtein(a, b)+Levenshtein(b, c) {
					t.Errorf("triangle inequality broken for %q %q %q", a, b, c)
				}
			}
		}
	}
}

func TestAnagrams(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{"both empty", "", "", true},
		{"only punctuation", "!!", "", true},
		{"classic", "listen", "silent", true},
		{"phrase", "Dormitory", "dirty room", true},
		{"astronomer", "Astronomer", "Moon starer", true},
		{"different letters", "a", "b", false},
		{"case insensitive", "a", "A", true},
		{"length differs", "abc", "ab", false},
		{"multiplicity differs", "aab", "abb", false},
		{"extra letter", "abc", "abcc", false},
		{"digits", "123", "321", true},
		{"unicode", "École", "cole é", true},
		{"digit vs letter", "a1", "aa", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Anagrams(tc.a, tc.b); got != tc.want {
				t.Errorf("Anagrams(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
			if got := Anagrams(tc.b, tc.a); got != tc.want {
				t.Errorf("Anagrams(%q, %q) = %v, want %v (symmetry)", tc.b, tc.a, got, tc.want)
			}
		})
	}
}
