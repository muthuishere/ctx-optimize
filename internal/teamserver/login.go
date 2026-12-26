package teamserver

// Sign-in of a command line (`profile login`). No server remembers anything:
// what it needs is signed, so any server with the same tokens can go on.
//
//	CLI:     makes a secret, opens the page with the secret's hash
//	browser: signed in with the team's token, the person presses Allow and gets
//	         a code, good for two minutes
//	CLI:     swaps the code and its secret for a token of its own
//
// A code is of no use to whoever sees it in an address or a log: only the CLI
// that started has the secret.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	codeFor     = 2 * time.Minute
	cliFor      = 90 * 24 * time.Hour
	tokenPrefix = "ctx1_"
)

// user is who a request comes from. The name is what the CLI called itself: it
// helps to read the audit log, it proves nothing.
type user struct {
	role role
	name string
}

// claims is the signed content of a code or a CLI token.
type claims struct {
	Role  role   `json:"r"`
	Until int64  `json:"u"`
	Name  string `json:"n"`
	Hash  string `json:"h,omitempty"` // of the CLI's secret; codes only
}

// sign always uses the admin token, so nobody with the read token can sign for
// themselves. Changing a token ends what was signed with it: the admin token
// everything, the read token the readers'. what keeps a cookie, a code and a
// CLI token apart.
func (s *Server) sign(what string, r role, body string) string {
	key := s.admin
	if r != admin {
		key += "\x00" + s.read
	}
	m := hmac.New(sha256.New, []byte(what+":"+key))
	m.Write([]byte(body))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) issue(what string, c claims) string {
	data, _ := json.Marshal(c)
	body := base64.RawURLEncoding.EncodeToString(data)
	return body + "." + s.sign(what, c.Role, body)
}

func parseClaims(v string) (c claims, body, mac string, ok bool) {
	body, mac, ok = strings.Cut(v, ".")
	data, err := base64.RawURLEncoding.DecodeString(body)
	if !ok || err != nil || json.Unmarshal(data, &c) != nil || c.Role != reader && c.Role != admin {
		return claims{}, "", "", false
	}
	return c, body, mac, true
}

func (s *Server) accept(what, v string) (claims, bool) {
	c, body, mac, ok := parseClaims(v)
	if !ok || !same(mac, s.sign(what, c.Role, body)) || time.Now().Unix() > c.Until {
		return claims{}, false
	}
	return c, true
}

// TokenInfo reads until when a CLI token is good and whether it is an admin's.
// It checks nothing: it is for showing to its owner.
func TokenInfo(token string) (until time.Time, isAdmin, ok bool) {
	c, _, _, ok := parseClaims(strings.TrimPrefix(token, tokenPrefix))
	return time.Unix(c.Until, 0), c.Role == admin, ok && strings.HasPrefix(token, tokenPrefix)
}

var (
	hashRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	nameRe = regexp.MustCompile(`[^A-Za-z0-9@._-]+`)
)

// Hash is what the CLI shows of its secret.
func Hash(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// allowLogin is the page's Allow button. It takes the browser's session only: a
// CLI token must not be able to renew itself for ever.
func (s *Server) allowLogin(w http.ResponseWriter, r *http.Request, who user) {
	var q struct{ Hash, Name string }
	if !body(w, r, &q) {
		return
	}
	if r.Header.Get("Authorization") != "" {
		fail(w, 403, "this needs the browser")
		return
	}
	if !hashRe.MatchString(q.Hash) {
		fail(w, 400, "the sign-in link is not complete; start again with: ctx-optimize profile login")
		return
	}
	name := nameRe.ReplaceAllString(q.Name, "-")
	name = name[:min(len(name), 64)]
	code := s.issue("code", claims{Role: who.role, Until: time.Now().Add(codeFor).Unix(), Name: name, Hash: q.Hash})
	s.audit(r.Context(), who.name, "login", name)
	reply(w, 200, map[string]string{"code": code})
}

// Check is what the terminal and the page both show of a sign-in, so that a
// person sees that the page belongs to their own command.
func Check(hash string) string { return hash[:min(len(hash), 6)] }

// finishLogin is the CLI's half.
func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var q struct{ Code, Secret string }
	if !body(w, r, &q) {
		return
	}
	c, ok := s.accept("code", q.Code)
	if !ok || !same(c.Hash, Hash(q.Secret)) {
		fail(w, 401, "the code is not valid or older than two minutes; start again")
		return
	}
	until := time.Now().Add(cliFor)
	reply(w, 200, map[string]string{"token": tokenPrefix + s.issue("cli", claims{Role: c.Role, Until: until.Unix(), Name: c.Name})})
}
