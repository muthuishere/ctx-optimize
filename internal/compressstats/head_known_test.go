package compressstats

import "testing"

// Owner decision: a refused command gives "", a plain unknown word gives
// "other", a known tool gives its name. No leak case may ever give the secret.
func TestCommandHeadKnownToolsOnly(t *testing.T) {
	leaks := []string{
		"FOO=a\\;hunter2 make", "FOO=a\\|hunter2 make", "FOO=a\\&hunter2 make", "FOO=a\\(hunter2 make",
		"FOO=a\\\nhunter2 make", "<<<hunter2 cat", ">hunter2 make", "&>hunter2 make", "2>/tmp/hunter2 make",
		"<secrets.txt mysql", "#hunter2 make", "!hunter2", "TOKEN\uFF1Dhunter2 make",
		"sudo -p hunter2 make", "env -u SECRETVAR make", "npx -p pkg tsc", "sudo -u root make",
		"FOO='my secret pass' make", "FOO=\"a;hunter2 b\" make", "git clone http://u:hunter2@h/r",
		"http://u:hunter2@h make", "= hunter2", "=x hunter2", "1FOO=x hunter2", "a.b=x hunter2", "a-b=c hunter2",
		"FOO=secret\vhunter2", "FOO=secret\fhunter2", "FOO=secret\rhunter2", "exec\vhunter2", "\vhunter2",
		"hunter2() { ls; }", "TOKEN=sk\\ live make test",
	}
	for _, in := range leaks {
		got := CommandHead(in)
		if got != "" && got != "other" && got != "make" && got != "git" && got != "tsc" && got != "mysql" && got != "cat" {
			t.Errorf("CommandHead(%q) = %q: not a known tool name or empty", in, got)
		}
		if got == "hunter2" || got == "live" || got == "secret" {
			t.Errorf("CommandHead(%q) leaked %q", in, got)
		}
	}
	cases := map[string]string{
		"go test ./...":    "go",
		"mytool x":         "other",
		"hunter2 make":     "other",
		"make -j4":         "make",
		"sudo make":        "make",
		"cd x && go build": "go",
	}
	for in, want := range cases {
		if got := CommandHead(in); got != want {
			t.Errorf("CommandHead(%q) = %q, want %q", in, got, want)
		}
	}
}
