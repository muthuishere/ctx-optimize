package app

// `profile login`: the browser signs this machine in to a team server (ADR
// 2026-12-26-query-server). The token that comes back is this machine's own.

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/profile"
	"github.com/muthuishere/ctx-optimize/internal/teamserver"
)

const tokensDir = ".tokens"

var (
	loginWait   = 5 * time.Minute
	loginInput  = func() io.Reader { return os.Stdin }
	openBrowser = func(url string) error {
		name, args := "xdg-open", []string{url}
		switch runtime.GOOS {
		case "darwin":
			name = "open"
		case "windows":
			name, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
		}
		return exec.Command(name, args...).Start()
	}
)

func tokenPath(root, name string) string { return filepath.Join(root, tokensDir, name) }

func ownToken(root, name string) string { return "${file:" + tokenPath(root, name) + "}" }

func fromKeyboard(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// loginProfile signs in to the server of a profile. With an address it makes
// the profile first (or moves it there).
func loginProfile(root, name, addr string, noBrowser bool, stdout io.Writer) error {
	pf, err := profile.Load(root)
	if err != nil {
		return err
	}
	p, ok := pf.Profiles[name]
	if addr != "" {
		p.URL = addr
	} else if !ok {
		return fmt.Errorf("no profile %q; give the server's address too: ctx-optimize profile login %s https://...", name, name)
	}
	p.Token = ownToken(root, name)
	if err := profile.Check(name, p); err != nil {
		return err
	}
	b := make([]byte, 32)
	rand.Read(b)
	secret := hex.EncodeToString(b)

	codes := make(chan string, 1)
	ask := url.Values{"login": {teamserver.Hash(secret)}, "name": {thisMachine()}}
	paste := noBrowser || os.Getenv("SSH_CONNECTION") != ""
	if !paste {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return errors.New("no local port is free; use --no-browser")
		}
		ask.Set("port", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
		srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			code := r.URL.Query().Get("code")
			if r.Method != "GET" || r.URL.Path != "/" || code == "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Referrer-Policy", "no-referrer")
			io.WriteString(w, "Back to the terminal: it says whether the sign-in worked. You can close this tab.\n")
			select {
			case codes <- code:
			default:
			}
		})}
		go srv.Serve(ln)
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			srv.Shutdown(ctx) // lets the page arrive
		}()
	}
	page := strings.TrimRight(p.URL, "/") + "/#" + ask.Encode()
	check := teamserver.Check(ask.Get("login"))
	if paste {
		in := loginInput()
		if f, ok := in.(*os.File); ok && !fromKeyboard(f) {
			return errors.New("without a browser on this machine the code is pasted into a terminal; run this in one, or use: ctx-optimize profile add NAME URL --token '${env:NAME}'")
		}
		go func() {
			for sc := bufio.NewScanner(in); sc.Scan(); {
				if c := strings.TrimSpace(sc.Text()); c != "" {
					codes <- c
				}
			}
		}()
		fmt.Fprintf(stdout, "Open this page, check that it shows %s, press Allow, and paste the code here:\n\n  %s\n\n", check, page)
	} else {
		fmt.Fprintf(stdout, "Opening your browser; the page must show %s. If it does not open, use this address:\n\n  %s\n\n", check, page)
		openBrowser(page)
	}
	cl := &client{c: choice{name: name, p: p}}
	end := time.After(loginWait)
	for {
		var code string
		select {
		case code = <-codes:
		case <-end:
			return errors.New("nobody pressed Allow in time; run it again")
		}
		token, err := cl.finishLogin(code, secret)
		if err != nil { // a wrong paste, or a page that is not ours: keep waiting
			fmt.Fprintf(stdout, "%v\n", err)
			continue
		}
		if err := saveToken(root, name, token); err != nil {
			return err
		}
		if err := profile.Add(root, name, p); err != nil {
			return err
		}
		until, admin, _ := teamserver.TokenInfo(token)
		as := "you can look things up and sync"
		if admin {
			as = "you are an admin"
		}
		fmt.Fprintf(stdout, "Signed in to %s until %s; %s.\nUse it in a repo with: ctx-optimize profile use %s\n", p.URL, until.Format("2 Jan 2006"), as, name)
		if p.ClearText() {
			fmt.Fprintln(stdout, "note: http sends the token unencrypted; use https outside your own machine")
		}
		return nil
	}
}

func (cl *client) finishLogin(code, secret string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := cl.do(ctx, "POST", "/v1/login", map[string]string{"code": code, "secret": secret})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var a struct{ Token string }
	if json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&a) != nil || a.Token == "" {
		return "", errors.New("the answer did not arrive whole")
	}
	return a.Token, nil
}

// thisMachine is what the page and the audit log call this command line.
func thisMachine() string {
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	if u, err := user.Current(); err == nil {
		return filepath.Base(u.Username) + "@" + host
	}
	return host
}

// saveToken writes the file only its owner can read.
func saveToken(root, name, token string) error {
	dir := filepath.Join(root, tokensDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot make %s", dir)
	}
	tmp, err := os.CreateTemp(dir, ".new-*") // created 0600
	if err != nil {
		return fmt.Errorf("cannot write in %s", dir)
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(token + "\n")
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), tokenPath(root, name))
	}
	if err != nil {
		return fmt.Errorf("cannot write in %s", dir)
	}
	return nil
}

// signInAgain explains a refused or missing token of `profile login`, or "".
func signInAgain(name, tokenRef, token string) string {
	if !strings.Contains(tokenRef, string(filepath.Separator)+tokensDir+string(filepath.Separator)) {
		return ""
	}
	why := "the sign-in is no longer valid"
	if until, _, ok := teamserver.TokenInfo(token); ok && time.Now().After(until) {
		why = "the sign-in ended on " + until.Format("2 Jan 2006")
	} else if token == "" {
		why = "not signed in on this machine"
	}
	return why + "; a person has to run: ctx-optimize profile login " + name
}
