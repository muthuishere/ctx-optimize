package teamserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/secretref"
)

const gitTimeout = 30 * time.Minute

// gitCmd runs the machine's git without prompts, hooks, submodules, links or
// anything a repo could make it start.
func (s *Server) gitCmd(ctx context.Context, host string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	base := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.symlinks=false", "-c", "submodule.recurse=false",
		"-c", "protocol.ext.allow=never", "-c", "core.fsmonitor=false", "-c", "gc.auto=0"}
	env := append(slices.DeleteFunc(os.Environ(), secretVar), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND=ssh -oBatchMode=yes", "GIT_LFS_SKIP_SMUDGE=1")
	g, _ := s.git()
	var secret, to string
	if ref, err := secretref.Parse(g.Hosts[host].Login); err == nil && host != "" {
		if secret, err = ref.Value(); err != nil {
			return "", err
		}
		// The value travels in git's environment, never on a command line, and
		// only to this host: git before 2.50 also hands it to one it redirects
		// to, so git follows no redirect here (see sameHost).
		if to, err = s.effectiveHost(ctx, host); err != nil {
			return "", err
		}
		base = append(base, "-c", "http.followRedirects=false", "-c", "credential.helper=", "-c", "credential."+to+`.helper=!f() { test "$1" = get && printf 'username=x-access-token\npassword=%s\n' "$CTX_GIT_VALUE"; }; f`)
		env = append(env, "CTX_GIT_VALUE="+secret)
	}
	var out, msg bytes.Buffer
	run := func(env []string) error {
		out.Reset()
		msg.Reset()
		c := exec.CommandContext(ctx, "git", append(slices.Clone(base), args...)...)
		c.Env = env
		c.WaitDelay = 5 * time.Second
		c.Stdout, c.Stderr = &out, &msg
		return c.Run()
	}
	err := run(env)
	if i := slices.Index(args, "--"); err != nil && to != "" && i >= 0 && redirected.MatchString(msg.String()) {
		// GitLab sends x to x.git, and a renamed repo to its new name: ask git
		// where to, and go there when it is the same host.
		_ = run(append(slices.Clone(env), "GIT_TRACE_CURL=1", "GIT_TRACE_CURL_NO_DATA=1"))
		moved, merr := sameHost(to, msg.String())
		if merr != nil {
			return "", merr
		}
		base = append(base, "-c", "url."+moved+".insteadOf="+args[i+1])
		err = run(env)
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("git is not installed on the server")
		}
		if ctx.Err() != nil {
			return "", errors.New("git took too long")
		}
		return "", gitError(msg.String(), secret)
	}
	return out.String(), nil
}

var (
	redirected = regexp.MustCompile(`returned error: 30\d`)
	locationRe = regexp.MustCompile(`(?i)<= Recv header: location: (\S+)`)
)

// sameHost is the repo address a redirect in git's trace leads to. Another host
// is an error: it must not get this one's token.
func sameHost(host, trace string) (string, error) {
	all := locationRe.FindAllStringSubmatch(trace, -1)
	from, err := url.Parse(host + "/")
	if err != nil || len(all) == 0 {
		return "", errors.New("git: the host sends this repo elsewhere, without saying where")
	}
	u, err := from.Parse(all[len(all)-1][1])
	if err != nil {
		return "", errors.New("git: the host sends this repo to an address that cannot be read")
	}
	if u.Scheme != from.Scheme || u.Host != from.Host {
		return "", fmt.Errorf("git: the host sends this repo to %s, which does not get its login: onboard the repo from there", u.Host)
	}
	path, ok := strings.CutSuffix(u.EscapedPath(), "/info/refs")
	if !ok || strings.ContainsAny(path, "=\\") {
		return "", errors.New("git: the host sends this repo to a page that is not a repo (is the login right?)")
	}
	return host + path, nil
}

// secretVar: other hosts' tokens and what sec supplied are not git's business.
func secretVar(kv string) bool {
	return strings.HasPrefix(kv, "CTX_GIT_") || strings.HasPrefix(kv, secretref.EnvPrefix)
}

// effectiveHost is where git really goes for a host: the machine's git config
// may send it to a mirror (url.<base>.insteadOf).
func (s *Server) effectiveHost(ctx context.Context, host string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "ls-remote", "--get-url", "https://"+host+"/x").Output()
	u, uerr := url.Parse(strings.TrimSpace(string(out)))
	if err != nil || uerr != nil || u.Host == "" {
		return "", errors.New("git: the address of " + host + " could not be read")
	}
	return u.Scheme + "://" + u.Host, nil
}

var urlLogin = regexp.MustCompile(`(://)[^/@\s]*@`)

func gitError(msg, secret string) error {
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "***")
	}
	msg = urlLogin.ReplaceAllString(msg, "$1")
	last := ""
	for _, l := range strings.Split(msg, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "fatal:") || strings.HasPrefix(l, "ERROR:") || strings.HasPrefix(l, "remote:") || last == "" {
			last = l
		}
	}
	return fmt.Errorf("git: %.200s", last)
}

func (s *Server) address(id string) (url, host string) {
	host, rest, _ := strings.Cut(id, "/")
	g, _ := s.git()
	if g.Hosts[host].Login == "ssh" {
		return "ssh://git@" + host + "/" + rest, host
	}
	return "https://" + id, host
}

var (
	branchRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./+@-]{0,199}$`)
	commitRe = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
)

// goodBranch: a name that is safe in a git command, a key and a message.
func goodBranch(b string) bool { return branchRe.MatchString(b) && !strings.Contains(b, "..") }

// heads is where a repo's branches are on its host right now.
type heads struct {
	def string            // the host's default branch
	at  map[string]string // branch -> commit; "" = HEAD
}

type noBranch string

func (b noBranch) Error() string {
	return fmt.Sprintf("there is no branch %q on the git host", string(b))
}

// remoteHeads asks the host for all of them at once, without fetching.
func (s *Server) remoteHeads(ctx context.Context, id string) (heads, error) {
	url, host := s.address(id)
	h := heads{at: map[string]string{}}
	out, err := s.gitCmd(ctx, host, "ls-remote", "--symref", "--", url, "HEAD", "refs/heads/*")
	if err != nil {
		return h, err
	}
	for _, l := range strings.Split(out, "\n") {
		what, ref, _ := strings.Cut(l, "\t")
		if d, ok := strings.CutPrefix(what, "ref: refs/heads/"); ok && ref == "HEAD" {
			h.def = d
		} else if b, isBranch := strings.CutPrefix(ref, "refs/heads/"); (isBranch || ref == "HEAD") && commitRe.MatchString(what) {
			if !isBranch {
				b = ""
			}
			h.at[b] = what
		}
	}
	if h.at[""] == "" && len(h.at) == 0 {
		return h, errors.New("the repo is empty")
	}
	return h, nil
}

// checkout leaves dir holding exactly the files of the branch's newest commit.
func (s *Server) checkout(ctx context.Context, id, branch, dir string) (commit string, err error) {
	url, host := s.address(id)
	ref := "HEAD"
	if branch != "" {
		ref = "refs/heads/" + branch
	}
	if _, err := os.Stat(dir + "/.git"); err != nil {
		if err := os.RemoveAll(dir); err != nil {
			return "", err
		}
		if _, err := s.gitCmd(ctx, "", "init", "-q", "--template=", "--", dir); err != nil {
			return "", err
		}
	}
	fetch := []string{"-C", dir, "fetch", "-q", "--no-tags", "--no-recurse-submodules"}
	if s.cfg.History != nil && !*s.cfg.History {
		fetch = append(fetch, "--depth=1")
	}
	if _, err := s.gitCmd(ctx, host, append(fetch, "--", url, ref)...); err != nil {
		return "", err
	}
	for _, a := range [][]string{{"reset", "-q", "--hard", "FETCH_HEAD"}, {"clean", "-ffdxq"}} {
		if _, err := s.gitCmd(ctx, "", append([]string{"-C", dir}, a...)...); err != nil {
			return "", err
		}
	}
	out, err := s.gitCmd(ctx, "", "-C", dir, "rev-parse", "HEAD")
	if commit = strings.TrimSpace(out); err != nil || !commitRe.MatchString(commit) {
		return "", errors.New("git: no commit after the checkout")
	}
	return commit, nil
}
