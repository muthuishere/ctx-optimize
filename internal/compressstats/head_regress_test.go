package compressstats

import "testing"

// Round-3 review cases: nothing that is a value, a quoted word or a credential
// fragment may come back as the command head.
func TestCommandHeadRound3Leaks(t *testing.T) {
	cases := map[string]string{
		"sudo -p hunter2 make":           "",
		"env -u SECRETVAR make":          "",
		"npx -p pkg tsc":                 "",
		"sudo -u root make":              "",
		"FOO='my secret pass' make":      "",
		"FOO=\"a;hunter2 b\" make":       "",
		"git clone http://u:hunter2@h/r": "git",
		"http://u:hunter2@h make":        "",
		"TOKEN=sk\\ live make test":      "make",
		"TOKEN=abc make test":            "make",
		"env -i FOO=1 go test":           "",
		"make test":                      "make",
		"cd repo && go build":            "go",
	}
	for in, want := range cases {
		if got := CommandHead(in); got != want {
			t.Errorf("CommandHead(%q) = %q, want %q", in, got, want)
		}
	}
}
