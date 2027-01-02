package teamserver

// Model 2: sign-ins. No server remembers them, so what a session, a code and a
// command line token are good for depends only on what was signed, the team's
// two tokens and the clock. Written from the rules in login.go's and
// server.go's comments. The real handlers run with testing/synctest's clock, so
// minutes and months pass at once. Bounded: every state up to the step bound.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/modelcheck"
)

const (
	sec       = 1
	codeLife  = 2 * 60 * sec            // "good for two minutes"
	webLife   = 12 * 60 * 60 * sec      // a browser session
	cliLife   = 90 * 24 * 60 * 60 * sec // a command line token
	olderThan = cliLife + 1             // all ages past this are the same
)

type signed struct {
	Role        role // nobody = not held
	Age         int  // seconds
	Admin, Read int  // which of the team's tokens were in force when signed
}

type signins struct {
	Admin, Read    int // how often each team token was changed
	Web, Code, CLI signed
	// what each is good for
	WebIs, CodeIs, CLIIs role
	Wrong                string // something accepted that never should be
}

type login struct {
	Do   string
	As   role // browser sign-in with this team token
	Wait int
}

func (s signins) good(t signed, life int) role {
	if t.Role == nobody || t.Age > life || t.Admin != s.Admin || t.Role != admin && t.Read != s.Read {
		return nobody
	}
	return t.Role
}

func (s signins) look() signins {
	s.WebIs, s.CodeIs, s.CLIIs = s.good(s.Web, webLife), s.good(s.Code, codeLife), s.good(s.CLI, cliLife)
	return s
}

func signinStep(s signins, a login) (signins, bool) {
	now := func(r role) signed { return signed{Role: r, Admin: s.Admin, Read: s.Read} }
	switch a.Do {
	case "browser sign-in":
		s.Web = now(a.As)
	case "allow":
		if s.Web.Role == nobody {
			return s, false
		}
		if r := s.good(s.Web, webLife); r != nobody {
			s.Code = now(r)
		}
	case "finish":
		if s.Code.Role == nobody {
			return s, false
		}
		if r := s.good(s.Code, codeLife); r != nobody {
			s.CLI = now(r)
		}
	case "finish with a wrong secret", "allow with the cli token", "browser sign-in with the cli token", "allow without the page's header":
		// none of these may change anything
		if s.Code.Role == nobody && s.CLI.Role == nobody && s.Web.Role == nobody {
			return s, false
		}
	case "change admin token":
		if s.Admin == 1 {
			return s, false
		}
		s.Admin++
	case "change read token":
		if s.Read == 1 {
			return s, false
		}
		s.Read++
	case "wait":
		for _, t := range []*signed{&s.Web, &s.Code, &s.CLI} {
			if t.Role != nobody {
				t.Age = min(t.Age+a.Wait, olderThan)
			}
		}
		if s.Web.Role == nobody && s.Code.Role == nobody && s.CLI.Role == nobody {
			return s, false
		}
	}
	return s.look(), true
}

func signinModel() modelcheck.Model[signins, login] {
	acts := []login{{Do: "browser sign-in", As: reader}, {Do: "browser sign-in", As: admin}, {Do: "allow"}, {Do: "finish"},
		{Do: "finish with a wrong secret"}, {Do: "allow with the cli token"}, {Do: "browser sign-in with the cli token"},
		{Do: "allow without the page's header"}, {Do: "change admin token"}, {Do: "change read token"},
		{Do: "wait", Wait: 60 * sec}, {Do: "wait", Wait: 61 * sec}, {Do: "wait", Wait: webLife}, {Do: "wait", Wait: cliLife}}
	return modelcheck.Model[signins, login]{
		Init:    []signins{{}},
		Actions: func(signins) []login { return acts },
		Step:    signinStep,
		Check: func(before signins, a login, after signins) string {
			switch {
			case after.Wrong != "":
				return after.Wrong
			case after.Admin != before.Admin && (after.WebIs != nobody || after.CodeIs != nobody || after.CLIIs != nobody):
				return "a sign-in outlives the admin token"
			case after.Read != before.Read && (after.WebIs == reader || after.CodeIs == reader || after.CLIIs == reader):
				return "a reader outlives the read token"
			case after.CodeIs != nobody && after.Code.Age > codeLife:
				return "a code is good after two minutes"
			}
			return ""
		},
	}
}

// fakeData swallows the audit lines the server writes.
type fakeData struct{ blob.Store }

func (fakeData) Put(context.Context, string, io.ReadSeeker, blob.Cond) (string, error) {
	return "", nil
}

type loginRig struct {
	s                 *Server
	st                signins
	web, code, cliTok string
}

const secret, otherSecret = "the-cli-secret", "someone-elses"

func teamToken(which string, gen int) string { return which + "-team-token-" + string(rune('0'+gen)) }

// replayed gives each replay its own bubble and clock: one shared bubble runs
// out of time after a few thousand 90-day waits (the runtime then crashes).
type replayed struct {
	t    *testing.T
	path []login
}

func (r *replayed) Reset(signins) error { r.path = nil; return nil }

func (r *replayed) Apply(a login) error { r.path = append(r.path, a); return nil }

func (r *replayed) Observe() (got signins, err error) {
	synctest.Test(r.t, func(*testing.T) {
		g := newLoginRig()
		for _, a := range r.path {
			if err = g.Apply(a); err != nil {
				return
			}
		}
		got, err = g.Observe()
	})
	return got, err
}

func newLoginRig() *loginRig {
	return &loginRig{s: &Server{admin: teamToken("admin", 0), read: teamToken("read", 0), opt: Options{Data: fakeData{}}}}
}

// call runs one real handler and returns the status, the reply and the cookie.
func call(h http.HandlerFunc, cookie, bearer string, xctx bool, in any) (int, map[string]any, string) {
	b, _ := json.Marshal(in)
	r := httptest.NewRequest("POST", "/", strings.NewReader(string(b)))
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if xctx {
		r.Header.Set("X-Ctx", "1")
	}
	w := httptest.NewRecorder()
	h(w, r)
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	set := ""
	for _, c := range w.Result().Cookies() {
		set = c.Value
	}
	return w.Code, out, set
}

func (g *loginRig) allow(cookie, bearer string, xctx bool) string {
	h := g.s.need(reader, g.s.allowLogin)
	_, out, _ := call(h, cookie, bearer, xctx, map[string]string{"Hash": Hash(secret), "Name": "me@mac"})
	c, _ := out["code"].(string)
	return c
}

func (g *loginRig) finish(code, with string) string {
	_, out, _ := call(g.s.finishLogin, "", "", false, map[string]string{"Code": code, "Secret": with})
	t, _ := out["token"].(string)
	return t
}

func (g *loginRig) Apply(a login) error {
	st := &g.st
	now := func(r role) signed { return signed{Role: r, Admin: st.Admin, Read: st.Read} }
	switch a.Do {
	case "browser sign-in":
		tok := teamToken("read", st.Read)
		if a.As == admin {
			tok = teamToken("admin", st.Admin)
		}
		_, _, set := call(g.s.signIn, "", "", false, map[string]string{"Token": tok})
		g.web, st.Web = set, now(a.As)
	case "allow":
		if c := g.allow(g.web, "", true); c != "" {
			// whose it is: what the server signed into it
			cl, _, _, _ := parseClaims(c)
			g.code, st.Code = c, now(cl.Role)
		}
	case "finish":
		if t := g.finish(g.code, secret); t != "" {
			cl, _, _, _ := parseClaims(strings.TrimPrefix(t, tokenPrefix))
			g.cliTok, st.CLI = t, now(cl.Role)
		}
	case "finish with a wrong secret":
		if g.finish(g.code, otherSecret) != "" {
			st.Wrong = "a code was swapped without its secret"
		}
	case "allow with the cli token":
		if g.allow("", g.cliTok, true) != "" {
			st.Wrong = "a cli token made itself a new code"
		}
	case "browser sign-in with the cli token":
		if _, _, set := call(g.s.signIn, "", "", false, map[string]string{"Token": g.cliTok}); set != "" {
			st.Wrong = "a cli token opened a browser session"
		}
	case "allow without the page's header":
		if g.allow(g.web, "", false) != "" {
			st.Wrong = "another site's form could press Allow"
		}
	case "change admin token":
		st.Admin++
		g.s.admin = teamToken("admin", st.Admin)
	case "change read token":
		st.Read++
		g.s.read = teamToken("read", st.Read)
	case "wait":
		time.Sleep(time.Duration(a.Wait) * time.Second)
		for _, t := range []*signed{&st.Web, &st.Code, &st.CLI} {
			if t.Role != nobody {
				t.Age = min(t.Age+a.Wait, olderThan)
			}
		}
	}
	return nil
}

// roleOf asks the real gate which role a request gets.
func (g *loginRig) roleOf(cookie, bearer string) role {
	got := nobody
	ask := func(want role) {
		call(g.s.need(want, func(http.ResponseWriter, *http.Request, user) { got = want }), cookie, bearer, true, nil)
	}
	ask(reader)
	ask(admin)
	return got
}

func (g *loginRig) Observe() (signins, error) {
	st := g.st
	st.WebIs, st.CodeIs, st.CLIIs = g.roleOf(g.web, ""), nobody, g.roleOf("", g.cliTok)
	if g.code != "" {
		if t := g.finish(g.code, secret); t != "" {
			cl, _, _, _ := parseClaims(strings.TrimPrefix(t, tokenPrefix))
			st.CodeIs = cl.Role
		}
	}
	// no value is good for anything but its own purpose
	if g.code != "" && (g.roleOf(g.code, "") != nobody || g.roleOf("", tokenPrefix+g.code) != nobody) {
		st.Wrong = "a code works as a session or a token"
	}
	if g.web != "" && g.roleOf("", tokenPrefix+g.web) != nobody {
		st.Wrong = "a browser session works as a token"
	}
	if g.cliTok != "" && g.roleOf(strings.TrimPrefix(g.cliTok, tokenPrefix), "") != nobody {
		st.Wrong = "a cli token works as a session"
	}
	return st, nil
}

func TestConformSignIns(t *testing.T) {
	depth := 6
	if testing.Short() {
		depth = 4
	}
	rep := modelcheck.Conform(signinModel(), modelcheck.Bound{Depth: depth}, &replayed{t: t})
	t.Logf("MODEL sign-ins (depth %d): %v", depth, rep)
	if rep.Failure != nil {
		t.Fatal(rep.Failure)
	}
}
