package compressstats

import "testing"

// Round-4 review: an allowlist. Every case here must give "" (no leak), and
// the plain cases must still name the command.
func TestCommandHeadAllowlist(t *testing.T) {
	leaks := []string{
		"FOO=a\\;hunter2 make",
		"FOO=a\\|hunter2 make",
		"FOO=a\\&hunter2 make",
		"FOO=a\\(hunter2 make",
		"FOO=a\\\nhunter2 make",
		"<<<hunter2 cat",
		">hunter2 make",
		"&>hunter2 make",
		"2>/tmp/hunter2 make",
		"<secrets.txt mysql",
		"#hunter2 make",
		"!hunter2",
		"TOKEN\uFF1Dhunter2 make",
	}
	for _, in := range leaks {
		if got := CommandHead(in); got != "" {
			t.Errorf("CommandHead(%q) = %q, want empty", in, got)
		}
	}
	ok := map[string]string{
		"go test ./...":                 "go",
		"make -j4":                      "make",
		"sudo make":                     "make",
		"cd x && go build":              "go",
		"PASS=abc env make":             "make",
		"exec nohup sudo env time make": "make",
	}
	for in, want := range ok {
		if got := CommandHead(in); got != want {
			t.Errorf("CommandHead(%q) = %q, want %q", in, got, want)
		}
	}
}
