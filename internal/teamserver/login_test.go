package teamserver

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// What is signed for one purpose, role or team token is good for nothing else.
func TestSignedValues(t *testing.T) {
	s := &Server{read: "read-token-123456", admin: "admin-token-12345"}
	later, past := time.Now().Add(time.Hour).Unix(), time.Now().Add(-time.Second).Unix()
	for _, what := range []string{"session", "code", "cli"} {
		good := s.issue(what, claims{Role: reader, Until: later, Name: "me@mac"})
		if c, ok := s.accept(what, good); !ok || c.Role != reader || c.Name != "me@mac" {
			t.Errorf("%s: its own value is refused", what)
		}
		for _, other := range []string{"session", "code", "cli"} {
			if _, ok := s.accept(other, good); ok != (other == what) {
				t.Errorf("a %s value as %s: %v", what, other, ok)
			}
		}
		if _, ok := s.accept(what, s.issue(what, claims{Role: reader, Until: past})); ok {
			t.Errorf("%s: an expired value is accepted", what)
		}
		body, mac, _ := strings.Cut(good, ".")
		up := base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(must(base64.RawURLEncoding.DecodeString(body))), `"r":1`, `"r":2`, 1)))
		for _, bad := range []string{"", ".", body, body + ".", up + "." + mac, body + "." + strings.Repeat("0", 64), good + "0"} {
			if _, ok := s.accept(what, bad); ok {
				t.Errorf("%s: %q is accepted", what, bad)
			}
		}
		// Someone who knows the read token cannot sign for themselves.
		if _, ok := s.accept(what, (&Server{read: s.read, admin: s.read}).issue(what, claims{Role: reader, Until: later})); ok {
			t.Errorf("%s: made with the read token alone", what)
		}
		// A new admin token ends all sign-ins, a new read token the readers'.
		boss := s.issue(what, claims{Role: admin, Until: later})
		n := &Server{read: s.read, admin: "another-token-1234"}
		if _, ok := n.accept(what, boss); ok {
			t.Errorf("%s: outlives the admin token", what)
		}
		if _, ok := n.accept(what, good); ok {
			t.Errorf("%s: a reader's outlives the admin token", what)
		}
		n = &Server{read: "another-token-1234", admin: s.admin}
		if _, ok := n.accept(what, boss); !ok {
			t.Errorf("%s: a new read token signs the admin out", what)
		}
		if _, ok := n.accept(what, good); ok {
			t.Errorf("%s: outlives the read token", what)
		}
	}
	tok := tokenPrefix + s.issue("cli", claims{Role: admin, Until: later, Name: "x"})
	if u := s.userOf(tok); u.role != admin || !strings.Contains(u.name, "x (admin)") {
		t.Errorf("%+v", u)
	}
	for _, bad := range []string{strings.TrimPrefix(tok, tokenPrefix), tokenPrefix, tokenPrefix + s.issue("session", claims{Role: admin, Until: later}), "", "."} {
		if u := s.userOf(bad); u.role != nobody {
			t.Errorf("%q is accepted", bad)
		}
	}
	if until, isAdmin, ok := TokenInfo(tok); !ok || !isAdmin || until.Unix() != later {
		t.Error("TokenInfo")
	}
	if _, _, ok := TokenInfo("ctx_other"); ok {
		t.Error("TokenInfo of a team token")
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
