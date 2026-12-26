package app

// Profiles: a lookup goes to this machine's graph or to a team server (ADR
// 2026-12-26-query-server). Without a chosen profile nothing here does any
// work beyond looking for one small file.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/profile"
	"github.com/muthuishere/ctx-optimize/internal/secretref"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/teamserver"
)

const profileEnv = "CTX_OPTIMIZE_PROFILE"

// cutProfile takes --profile NAME out of args.
func cutProfile(args []string) (rest []string, name string, err error) {
	for i := 0; i < len(args); i++ {
		v, eq := strings.CutPrefix(args[i], "--profile=")
		if !eq && args[i] != "--profile" {
			rest = append(rest, args[i])
			continue
		}
		if !eq {
			if i++; i < len(args) {
				v = args[i]
			}
		}
		if v == "" || strings.HasPrefix(v, "--") || name != "" {
			return nil, "", errors.New("--profile needs one name, for example --profile local")
		}
		name = v
	}
	return rest, name, nil
}

// asked is where a command was asked: which repo and which folder in it.
type asked struct {
	repo, folder, head, branch string
	why                        string // why repo is empty
}

func gitLine(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func whereAsked(dir string) asked {
	if dir != "" && dir != "." {
		if _, err := os.Stat(dir); err != nil {
			return asked{repo: orSame(profile.RepoID(dir), dir)} // --path names a repo on the server
		}
	} else {
		dir = "."
	}
	origin := gitLine(dir, "remote", "get-url", "origin")
	if origin == "" {
		return asked{why: "this folder has no git origin, so the server cannot tell which repo it is; name one with --path"}
	}
	id := profile.RepoID(origin)
	if id == "" { // an insteadOf rule may have rewritten it into something else
		id = profile.RepoID(gitLine(dir, "config", "--get", "remote.origin.url"))
	}
	if id == "" {
		return asked{why: "the git origin here is not a host/owner/repo address; name a repo with --path"}
	}
	a := asked{repo: id}
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-prefix", "HEAD", "--symbolic-full-name", "HEAD").Output()
	if l := strings.Split(string(out), "\n"); err == nil && len(l) >= 3 {
		a.folder, a.head = strings.TrimSuffix(l[0], "/"), l[1]
		a.branch, _ = strings.CutPrefix(l[2], "refs/heads/")
		if a.branch == l[2] {
			a.branch = "" // no branch is checked out
		}
	}
	return a
}

func orSame(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// choice is the profile a command uses and where it was asked.
type choice struct {
	name string // "local", or a key of profiles.yaml
	p    profile.Profile
	at   *asked // nil until something needed it
}

// chooseProfile: --profile, then CTX_OPTIMIZE_PROFILE, then what `profile use`
// set for this repo, then local.
func chooseProfile(flag, dir string) (choice, error) {
	name := flag
	if name == "" {
		name = os.Getenv(profileEnv)
	}
	if name == profile.Local {
		return choice{name: name}, nil // even when profiles.yaml is broken
	}
	root, err := store.Root("")
	if err != nil {
		if name == "" {
			return choice{name: profile.Local}, nil // the command says it better
		}
		return choice{}, err
	}
	pf, err := profile.Load(root)
	if err != nil {
		return choice{}, fmt.Errorf("%w; this machine's own graph: --profile local", err)
	}
	var at *asked
	if name == "" {
		if len(pf.For) == 0 {
			return choice{name: profile.Local}, nil
		}
		w := whereAsked(dir)
		at = &w
		if name = pf.For[w.repo]; name == "" && dir != "" {
			if _, err := os.Stat(dir); err != nil { // a repo that only a server can have: ask the one this folder uses
				name = pf.For[whereAsked("").repo]
			}
		}
		if name == "" || name == profile.Local {
			return choice{name: profile.Local}, nil
		}
	}
	p, ok := pf.Profiles[name]
	if !ok {
		return choice{}, fmt.Errorf("no profile %q; the ones you have: %s", name, profileNames(pf))
	}
	return choice{name, p, at}, nil
}

func profileNames(pf *profile.File) string {
	names := []string{profile.Local}
	for n := range pf.Profiles {
		names = append(names, n)
	}
	sort.Strings(names[1:])
	return strings.Join(names, ", ")
}

// dispatchProfile handles the commands a profile can send elsewhere. done=false:
// run the command here, with rest.
func dispatchProfile(cmd string, args []string, stdout, stderr io.Writer) (rest []string, code int, done bool) {
	fail := func(code int, err error) ([]string, int, bool) {
		fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
		return nil, code, true
	}
	lookup := lookupVerbs[cmd] != ""
	if wantsHelp(args) || cmd == "run" || cmd == "profile" {
		return args, 0, false
	}
	if !lookup && cmd != "server" && cmd != "code" {
		// Other commands always use this machine. Someone who set a profile for
		// everything must not mistake the answer for the server's.
		if n := os.Getenv(profileEnv); n != "" && n != profile.Local && readsGraph[cmd] {
			fmt.Fprintf(stderr, "[%s answers from this machine; profile %s covers query, card, affected and change-plan]\n", cmd, n)
		}
		return args, 0, false
	}
	rest, name, err := cutProfile(args)
	if err != nil {
		return fail(2, err)
	}
	if cmd == "code" {
		codeProfile = name
		return rest, 0, false
	}
	c, err := chooseProfile(name, pathArg(rest))
	if err != nil {
		return fail(1, err)
	}
	if cmd == "server" {
		if c.name == profile.Local {
			return fail(1, errors.New("`server` needs a team server: add --profile NAME, or run `ctx-optimize profile use NAME` in this repo"))
		}
		return rest, serverCommand(c, rest, stdout, stderr), true
	}
	if c.name == profile.Local {
		return rest, 0, false
	}
	if err := checkFlags(cmd, rest); err != nil {
		return fail(2, err)
	}
	return rest, remoteLookup(c, cmd, rest, stdout, stderr), true
}

// readsGraph are the commands that answer from the graph but not from a server.
var readsGraph = map[string]bool{"path": true, "explain": true, "hubs": true, "nodes": true, "edges": true, "deps": true, "verify": true,
	"boundaries": true, "drift": true, "services": true, "report": true, "export": true, "search": true, "status": true, "fresh": true}

func pathArg(args []string) string {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--path="); ok {
			return v
		}
		if a == "--path" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// client talks to one server.
type client struct {
	c     choice
	token string
}

// connect resolves the token. again != nil means: this command has been started
// once more through `sec`, which supplies it; its exit code is ours.
func connect(c choice, stdout, stderr io.Writer) (cl *client, again *int, err error) {
	ref, err := secretref.Parse(c.p.Token)
	if err != nil {
		return nil, nil, fmt.Errorf("profile %s: token: %w", c.name, err)
	}
	cmd, err := againWithSec([]secretref.Ref{ref})
	if err != nil {
		return nil, nil, fmt.Errorf("profile %s: %w", c.name, err)
	}
	if cmd != nil {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
		err := cmd.Run()
		var ee *exec.ExitError
		if err != nil && !errors.As(err, &ee) {
			return nil, nil, fmt.Errorf("profile %s: sec could not run", c.name)
		}
		code := cmd.ProcessState.ExitCode()
		return nil, &code, nil
	}
	tok, err := ref.Value()
	if err != nil {
		if s := signInAgain(c.name, c.p.Token, ""); s != "" {
			return nil, nil, fmt.Errorf("profile %s: %s; %s", c.name, s, useLocal)
		}
		return nil, nil, fmt.Errorf("profile %s: token: %w", c.name, err)
	}
	secretref.Forget()
	return &client{c, tok}, nil, nil
}

const useLocal = "this machine's own graph: --profile local"

func (cl *client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(cl.c.p.URL, "/")+path, rd)
	if err != nil {
		return nil, fmt.Errorf("profile %s: the url is not usable", cl.c.name)
	}
	if cl.token != "" {
		req.Header.Set("Authorization", "Bearer "+cl.token)
	}
	// The token goes to the address in the profile and nowhere else.
	h := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := h.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("profile %s: %s did not answer in time (timeout in profiles.yaml); %s", cl.c.name, cl.c.p.URL, useLocal)
		}
		return nil, fmt.Errorf("profile %s: %s cannot be reached; %s", cl.c.name, cl.c.p.URL, useLocal)
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer resp.Body.Close()
	var e struct{ Error string }
	json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&e)
	if s := signInAgain(cl.c.name, cl.c.p.Token, cl.token); resp.StatusCode == 401 && cl.token != "" && s != "" {
		e.Error = s
	}
	if e.Error == "" {
		if resp.Header.Get("X-Ctx-Version") != "" {
			e.Error = "the server is an older version and does not know this request"
		} else {
			e.Error = "that address is not a ctx-optimize server (" + resp.Status + ")"
		}
	}
	return nil, fmt.Errorf("profile %s: %s; %s", cl.c.name, e.Error, useLocal)
}

func remoteLookup(c choice, verb string, args []string, stdout, stderr io.Writer) int {
	fail := func(err error) int { fmt.Fprintf(stderr, "ctx-optimize: %v\n", err); return 1 }
	q := teamserver.Ask{Verb: verb, Args: []string{}}
	for i := 0; i < len(args); i++ {
		n, _, eq := strings.Cut(args[i], "=")
		switch n {
		case "--store":
			return fail(fmt.Errorf("--store is for this machine; %s", useLocal))
		case "--path":
			if !eq {
				i++
			}
		default:
			q.Args = append(q.Args, args[i])
		}
	}
	if c.at == nil {
		w := whereAsked(pathArg(args))
		c.at = &w
	}
	if c.at.repo == "" {
		return fail(fmt.Errorf("profile %s: %s; %s", c.name, c.at.why, useLocal))
	}
	q.Repo, q.Folder, q.Branch = c.at.repo, c.at.folder, c.at.branch
	cl, again, err := connect(c, stdout, stderr)
	if err != nil {
		return fail(err)
	} else if again != nil {
		return *again
	}
	limit := c.p.Timeout
	if limit == 0 {
		limit = profile.DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	resp, err := cl.do(ctx, "POST", "/v1/lookup", q)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	var a teamserver.Answer
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil || a.Commit == "" {
		return fail(fmt.Errorf("profile %s: the answer did not arrive whole; %s", c.name, useLocal))
	}
	src := stdout
	if slices.Contains(args, "--json") {
		src = stderr // the JSON stays valid
	}
	note := ""
	if a.Note != "" {
		note = "; " + a.Note
	}
	if c.at.head != "" && c.at.head != a.Commit {
		note += "; your checkout is on another commit, before editing use --profile local"
	}
	fmt.Fprintf(src, "[%s: %s%s @ %.7s, built %s ago%s]\n", c.name, a.Repo, inBranch(a.Branch), a.Commit, ago(a.Built), note)
	io.WriteString(stdout, a.Out)
	io.WriteString(stderr, a.Err)
	return a.Code
}

func inBranch(b string) string {
	if b == "" {
		return ""
	}
	return " (" + b + ")"
}

func ago(t time.Time) string {
	switch d := max(time.Since(t), 0); {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}

const serverUsage = "usage: ctx-optimize server repos | sync [REPO] [--branch NAME] | onboard HOST/OWNER/REPO [--branch NAME] | remove REPO [--branch NAME]   [--profile NAME]"

func serverCommand(c choice, args []string, stdout, stderr io.Writer) int {
	fail := func(err error) int { fmt.Fprintf(stderr, "ctx-optimize: %v\n", err); return 1 }
	if err := checkFlags("server", args); err != nil {
		fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
		return 2
	}
	f := parseFlags(args)
	do := ""
	if len(f.args) > 0 {
		do = f.args[0]
	}
	branch := f.strs["branch"]
	here := do == "sync" && len(f.args) == 1 // this checkout: its repo and its branch
	if do == "" || do == "repos" && (len(f.args) != 1 || branch != "") || do != "repos" && len(f.args) != 2 && !here ||
		!slices.Contains([]string{"repos", "onboard", "sync", "remove"}, do) {
		fmt.Fprintln(stderr, serverUsage)
		return 2
	}
	var repo string
	switch {
	case here:
		at := whereAsked("")
		if at.repo == "" {
			return fail(errors.New(at.why))
		}
		if repo = at.repo; branch == "" {
			branch = at.branch
		}
	case do == "onboard":
		if repo = profile.RepoID(f.args[1]); repo == "" {
			return fail(errors.New("a repo is written host/owner/repo, for example github.com/acme/api"))
		}
	case do != "repos":
		repo = orSame(profile.RepoID(f.args[1]), f.args[1])
	}
	cl, again, err := connect(c, stdout, stderr)
	if err != nil {
		return fail(err)
	} else if again != nil {
		return *again
	}
	if do == "repos" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := cl.do(ctx, "GET", "/v1/repos", nil)
		if err != nil {
			return fail(err)
		}
		defer resp.Body.Close()
		var l struct{ Repos []teamserver.RepoLine }
		if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
			return fail(errors.New("the answer did not arrive whole"))
		}
		if f.bools["json"] {
			emit(stdout, l.Repos)
			return 0
		}
		if len(l.Repos) == 0 {
			fmt.Fprintln(stdout, "no repos yet; add one with: ctx-optimize server onboard HOST/OWNER/REPO")
		}
		for _, r := range l.Repos {
			name := r.ID + inBranch(r.Branch)
			if !r.Main {
				name = "  branch " + r.Branch
			}
			fmt.Fprintf(stdout, "%s  %.7s  built %s ago  %.1f MB\n", name, r.Commit, ago(r.Built), float64(r.Bytes)/(1<<20))
			if r.Error != "" {
				fmt.Fprintf(stdout, "  last sync failed: %s\n", r.Error)
			}
		}
		return 0
	}
	resp, err := cl.do(context.Background(), "POST", "/v1/repos/"+do, map[string]string{"repo": repo, "branch": branch})
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	for d := json.NewDecoder(resp.Body); ; {
		var p teamserver.Progress
		if err := d.Decode(&p); err != nil {
			return fail(errors.New("the connection ended before the server was done; see: ctx-optimize server repos"))
		}
		switch {
		case p.Error != "":
			return fail(errors.New(p.Error))
		case p.Done:
			fmt.Fprintf(stdout, "%s: %s done\n", repo, do)
			return 0
		case p.Say != "":
			fmt.Fprintln(stdout, p.Say)
		}
	}
}

const profileUsage = "usage: ctx-optimize profile | profile login NAME [URL] [--no-browser] | profile add NAME URL --token '${env:NAME}' [--timeout 3s] | profile use NAME | profile remove NAME"

func cmdProfile(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	do := ""
	if len(f.args) > 0 {
		do = f.args[0]
	}
	switch {
	case do == "" || do == "list" && len(f.args) == 1:
		return listProfiles(root, stdout)
	case do == "add" && len(f.args) == 3:
		p := profile.Profile{URL: f.args[2], Token: f.strs["token"]}
		if t := f.strs["timeout"]; t != "" {
			if p.Timeout, err = time.ParseDuration(t); err != nil || p.Timeout <= 0 {
				return errors.New("--timeout must look like 3s")
			}
		}
		if err := profile.Add(root, f.args[1], p); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "profile %s added. Use it in a repo with: ctx-optimize profile use %s\n", f.args[1], f.args[1])
		if p.ClearText() {
			fmt.Fprintln(stdout, "note: http sends the token unencrypted; use https outside your own machine")
		}
		return nil
	case do == "login" && (len(f.args) == 2 || len(f.args) == 3):
		addr := ""
		if len(f.args) == 3 {
			addr = f.args[2]
		}
		return loginProfile(root, f.args[1], addr, f.bools["no-browser"], stdout)
	case do == "remove" && len(f.args) == 2:
		if err := profile.Remove(root, f.args[1]); err != nil {
			return err
		}
		os.Remove(tokenPath(root, f.args[1]))
		fmt.Fprintf(stdout, "profile %s removed; repos that used it are back to local\n", f.args[1])
		return nil
	case do == "use" && len(f.args) == 2:
		at := whereAsked(f.strs["path"])
		if at.repo == "" {
			return errors.New(at.why)
		}
		if err := profile.Use(root, at.repo, f.args[1]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s now asks %s\n", at.repo, f.args[1])
		return nil
	}
	return errors.New(profileUsage)
}

func listProfiles(root string, stdout io.Writer) error {
	pf, err := profile.Load(root)
	if err != nil {
		return err
	}
	c, err := chooseProfile("", "")
	if err != nil {
		return err
	}
	names := strings.Split(profileNames(pf), ", ")
	health := make([]chan string, len(names))
	for i, n := range names {
		if n == profile.Local {
			continue
		}
		ch := make(chan string, 1)
		health[i] = ch
		go func() { ch <- answers(pf.Profiles[n]) }()
	}
	for i, n := range names {
		mark := " "
		if n == c.name {
			mark = "*"
		}
		if n == profile.Local {
			fmt.Fprintf(stdout, "%s %-12s this machine\n", mark, n)
			continue
		}
		fmt.Fprintf(stdout, "%s %-12s %s  %s  %s\n", mark, n, pf.Profiles[n].URL, tokenLine(root, n, pf.Profiles[n].Token), <-health[i])
	}
	repos := make([]string, 0, len(pf.For))
	for r := range pf.For {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	for _, r := range repos {
		fmt.Fprintf(stdout, "  %s uses %s\n", r, pf.For[r])
	}
	return nil
}

func tokenLine(root, name, ref string) string {
	if ref != ownToken(root, name) {
		return "token " + ref
	}
	data, _ := os.ReadFile(tokenPath(root, name))
	until, _, ok := teamserver.TokenInfo(strings.TrimSpace(string(data)))
	if !ok || time.Now().After(until) {
		return "signed out"
	}
	return "signed in until " + until.Format("2 Jan 2006")
}

// answers asks a server's health page; no token is sent.
func answers(p profile.Profile) string {
	ctx, cancel := context.WithTimeout(context.Background(), profile.DefaultTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(p.URL, "/")+"/healthz", nil)
	if err != nil {
		return "bad url"
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "no answer"
	}
	defer resp.Body.Close()
	if v := resp.Header.Get("X-Ctx-Version"); resp.StatusCode == 200 && v != "" {
		return "answers, version " + v
	}
	return "answers, but is not a ctx-optimize server"
}

// codeProfile is --profile of the running `code` command.
var codeProfile string

// profiledLookup is a lookup made by a Code Mode program: it follows the same
// profile as the command would.
func profiledLookup(verb string, args []string, stdout, stderr io.Writer) error {
	c, err := chooseProfile(codeProfile, pathArg(args))
	if err != nil {
		return err
	}
	if c.name == profile.Local {
		return runLookup(verb, args, stdout, stderr)
	}
	if p, err := secretref.Parse(c.p.Token); err == nil && p.Source == "sec" {
		if _, err := p.Value(); err != nil {
			return errors.New("a program cannot use a ${sec:...} token yet; use ${env:...} for this profile, or --profile local")
		}
	}
	var msg bytes.Buffer
	if code := remoteLookup(c, verb, args, stdout, &msg); code != 0 {
		return errors.New(strings.TrimPrefix(strings.TrimSpace(msg.String()), "ctx-optimize: "))
	}
	_, err = stderr.Write(msg.Bytes())
	return err
}
