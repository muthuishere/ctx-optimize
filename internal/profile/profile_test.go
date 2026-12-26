package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEditsKeepTheRest(t *testing.T) {
	root := t.TempDir()
	if f, err := Load(root); err != nil || len(f.Profiles) != 0 {
		t.Fatalf("%v %v", f, err)
	}
	const before = "# mine\nprofiles:\n  remote: # the office\n    url: https://a.example.com\n    token: ${env:A}\n    timeout: 5s\n"
	os.WriteFile(filepath.Join(root, FileName), []byte(before), 0o600)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(Add(root, "remote-2", Profile{URL: "https://b.example.com", Token: "${sec:B}"}))
	must(Use(root, "github.com/a/b", "remote-2"))
	must(Use(root, "github.com/a/c", "remote"))
	must(Add(root, "remote", Profile{URL: "https://c.example.com", Token: "${env:A}"}))
	f, err := Load(root)
	must(err)
	if p := f.Profiles["remote"]; p.URL != "https://c.example.com" || p.Timeout != 5*time.Second || f.For["github.com/a/b"] != "remote-2" {
		t.Fatalf("%+v", f)
	}
	data, _ := os.ReadFile(filepath.Join(root, FileName))
	for _, want := range []string{"# mine", "# the office"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("lost %q:\n%s", want, data)
		}
	}
	must(Remove(root, "remote-2"))
	must(Use(root, "github.com/a/c", Local))
	if f, err = Load(root); err != nil || len(f.For) != 0 || len(f.Profiles) != 1 {
		t.Fatalf("%+v %v", f, err)
	}
	if Remove(root, "nope") == nil || Use(root, "github.com/a/b", "nope") == nil {
		t.Fatal("an unknown profile was accepted")
	}
	if fi, _ := os.Stat(filepath.Join(root, FileName)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestRefused(t *testing.T) {
	for name, text := range map[string]string{
		"plain token":  "profiles: {r: {url: 'https://a.b', token: hunter2}}",
		"local":        "profiles: {local: {url: 'https://a.b', token: '${env:hunter2}'}}",
		"unknown key":  "profiles: {r: {url: 'https://a.b', tokn: hunter2}}",
		"login in url": "profiles: {r: {url: 'https://u:hunter2@a.b', token: '${env:A}'}}",
		"scheme":       "profiles: {r: {url: 'file:///hunter2', token: '${env:A}'}}",
		"undefined":    "profile_for: {github.com/a/b: gone}",
		"not yaml":     "profiles: [hunter2",
		"wrong type":   "profiles: hunter2",
	} {
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, FileName), []byte(text), 0o600)
		_, err := Load(root)
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", name, err)
		}
		if Add(root, "x", Profile{URL: "https://a.b", Token: "${env:A}"}) == nil {
			t.Errorf("%s: edited a broken file", name)
		}
		if now, _ := os.ReadFile(filepath.Join(root, FileName)); string(now) != text {
			t.Errorf("%s: the file changed", name)
		}
	}
}

func TestRepoID(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/api.git":            "github.com/acme/api",
		"https://user:pw@GitHub.com/acme/api/":       "github.com/acme/api",
		"git@github.com:acme/api.git":                "github.com/acme/api",
		"ssh://git@git.acme.com:2222/team/sub/a.git": "git.acme.com/team/sub/a",
		"github.com/acme/api":                        "github.com/acme/api",
		"/srv/git/api.git":                           "",
		"file:///srv/git/api":                        "",
		"ext::sh -c id":                              "",
		"https://github.com/../../etc":               "",
		"https://github.com/-x/y":                    "",
		"C:\\code\\api":                              "",
		"api":                                        "",
		"":                                           "",
	} {
		if got := RepoID(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestClearText(t *testing.T) {
	for u, want := range map[string]bool{"https://a.b": false, "http://a.b": true, "http://127.0.0.1:4747": false, "http://localhost:1": false, "http://10.0.0.1": true} {
		if got := (Profile{URL: u}).ClearText(); got != want {
			t.Errorf("%s: %v", u, got)
		}
	}
}
