// Package teamserver is `serve` for a team (ADR 2026-12-26-query-server): it
// builds graphs from git, keeps them in a folder or a bucket, and answers
// lookups over HTTP. The disk of a container is only a cache.
package teamserver

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/muthuishere/ctx-optimize/internal/blob"
	"github.com/muthuishere/ctx-optimize/internal/profile"
	"github.com/muthuishere/ctx-optimize/internal/secretref"
)

const (
	configFile  = "server.yaml"
	pluginsFile = "plugins.yaml"
	tokenFile   = "server.token"
	maxConfig   = 256 << 10
)

// Config is server.yaml: written by the owner, only ever read by the server.
type Config struct {
	Listen string `yaml:"listen"`
	Tokens *struct {
		Read  string `yaml:"read"`
		Admin string `yaml:"admin"`
	} `yaml:"tokens"`
	Repos struct {
		Allow []string `yaml:"allow"`
	} `yaml:"repos"`
	Git struct {
		Hosts map[string]HostLogin `yaml:"hosts"`
	} `yaml:"git"`
	Sync      *bool         `yaml:"sync"` // off: this server only answers
	SyncEvery time.Duration `yaml:"sync_every"`
	CacheMB   int           `yaml:"cache_mb"`
	Branches  *int          `yaml:"branches"` // how many more branches per repo; 0 = only the repo's own
	History   *bool         `yaml:"history"`  // off: fetch the newest commit only, and change-plan has no "changes together"
}

// HostLogin says how git signs in to one host: "machine" (the git set up on
// this machine, the default), "ssh", or a reference to a token.
type HostLogin struct {
	Login string `yaml:"login" json:"login"`
}

// Plugins is plugins.yaml: what the Settings page saved.
type Plugins struct {
	Git GitSettings `yaml:"git"`
}

type GitSettings struct {
	Allow []string             `yaml:"allow,omitempty" json:"allow"`
	Hosts map[string]HostLogin `yaml:"hosts,omitempty" json:"hosts"`
}

var lineRe = regexp.MustCompile(`line \d+`)

// decode is strict and never quotes the file: someone may have pasted a token.
func decode(name string, data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		at := ""
		if l := lineRe.FindString(err.Error()); l != "" {
			at = " at " + l
		}
		return fmt.Errorf("%s is not valid%s: an unknown setting or a wrong value", name, at)
	}
	return nil
}

func parseConfig(data []byte) (*Config, error) {
	c := &Config{}
	if err := decode(configFile, data, c); err != nil {
		return nil, err
	}
	if c.SyncEvery == 0 {
		c.SyncEvery = 5 * time.Minute
	}
	if c.SyncEvery < 10*time.Second {
		return nil, fmt.Errorf("%s: sync_every must be at least 10s", configFile)
	}
	if c.CacheMB == 0 {
		c.CacheMB = 256
	}
	if c.CacheMB < 0 {
		return nil, fmt.Errorf("%s: cache_mb must be positive", configFile)
	}
	if c.branches() < 0 {
		return nil, fmt.Errorf("%s: branches must be 0 or more", configFile)
	}
	g := GitSettings{c.Repos.Allow, c.Git.Hosts}
	if err := g.check(false); err != nil {
		return nil, fmt.Errorf("%s: %w", configFile, err)
	}
	return c, nil
}

func (c *Config) syncs() bool { return c.Sync == nil || *c.Sync }

func (c *Config) branches() int {
	if c.Branches == nil {
		return 50
	}
	return *c.Branches
}

var gitName = regexp.MustCompile(`^CTX_GIT_[A-Z0-9_]+$`)

// check validates git settings. fromPage adds the page's limit: it may name
// only CTX_GIT_ secrets, so an admin cannot send another secret of this machine
// to a host they choose.
func (g GitSettings) check(fromPage bool) error {
	for _, p := range g.Allow {
		if _, err := path.Match(p, "x"); err != nil || !strings.Contains(p, "/") || strings.HasPrefix(p, "*") || !strings.Contains(strings.SplitN(p, "/", 2)[0], ".") {
			return fmt.Errorf("allow: %q must look like github.com/acme/*", p)
		}
	}
	for h, l := range g.Hosts {
		if strings.Contains(h, "/") || !profile.ValidRepoID(h+"/a/b") {
			return fmt.Errorf("hosts: %q is not a host name", h)
		}
		if l.Login == "" || l.Login == "machine" || l.Login == "ssh" {
			continue
		}
		r, err := secretref.Parse(l.Login)
		if err != nil {
			return fmt.Errorf("hosts: %s: login must be machine, ssh or a reference: %w", h, err)
		}
		if fromPage && (r.Source != "env" && r.Source != "sec" || !gitName.MatchString(r.Name)) {
			return fmt.Errorf("hosts: %s: only ${env:CTX_GIT_...} and ${sec:CTX_GIT_...} can be used from this page", h)
		}
	}
	return nil
}

// merged is what applies: server.yaml wins, the page fills in what it left out.
func merged(c *Config, p Plugins) (g GitSettings, allowLocked bool) {
	g = GitSettings{Allow: p.Git.Allow, Hosts: map[string]HostLogin{}}
	if allowLocked = c.Repos.Allow != nil; allowLocked {
		g.Allow = c.Repos.Allow
	}
	for h, l := range p.Git.Hosts {
		g.Hosts[h] = l
	}
	for h, l := range c.Git.Hosts {
		g.Hosts[h] = l
	}
	return g, allowLocked
}

func (g GitSettings) allows(id string) bool {
	for _, p := range g.Allow {
		if ok, _ := path.Match(p, id); ok {
			return true
		}
	}
	return false
}

// tokens returns the read and admin tokens, making them on the first start of
// a one-folder server.
func (s *Server) tokens(say io.Writer) (read, admin string, err error) {
	if t := s.cfg.Tokens; t != nil {
		for _, x := range []struct {
			name, ref string
			to        *string
		}{{"read", t.Read, &read}, {"admin", t.Admin, &admin}} {
			r, err := secretref.Parse(x.ref)
			if err == nil {
				*x.to, err = r.Value()
			}
			if err != nil {
				return "", "", fmt.Errorf("%s: tokens: %s: %w", configFile, x.name, err)
			}
			if len(*x.to) < 16 {
				return "", "", fmt.Errorf("%s: tokens: %s is shorter than 16 characters", configFile, x.name)
			}
			if r.Source == "env" {
				os.Unsetenv(r.Name) // git and other programs we start must not inherit it
			}
		}
		if read == admin {
			return "", "", fmt.Errorf("%s: the read and the admin token are the same", configFile)
		}
		return read, admin, nil
	}
	if s.opt.Bucket {
		return "", "", fmt.Errorf("%s has no tokens. With a bucket they must be configured, so that every server has the same ones", configFile)
	}
	file := filepath.Join(s.opt.Root, tokenFile)
	var f struct{ Read, Admin string }
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		f.Read, f.Admin = newToken(), newToken()
		data, _ = yaml.Marshal(f)
		w, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return "", "", fmt.Errorf("cannot write %s", file)
		}
		_, err = w.Write(data)
		if err = errors.Join(err, w.Close()); err != nil {
			return "", "", fmt.Errorf("cannot write %s", file)
		}
		fmt.Fprintf(say, "no tokens in %s, made new ones: %s\n", configFile, file)
		return f.Read, f.Admin, nil
	} else if err != nil {
		return "", "", fmt.Errorf("cannot read %s", file)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		return "", "", fmt.Errorf("%s can be read by others; run: chmod 600 %s", file, file)
	}
	if err := decode(tokenFile, data, &f); err != nil || len(f.Read) < 16 || len(f.Admin) < 16 || f.Read == f.Admin {
		return "", "", fmt.Errorf("%s is damaged; delete it and restart to get new tokens", file)
	}
	return f.Read, f.Admin, nil
}

func newToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return "ctx_" + hex.EncodeToString(b)
}

func loadPlugins(ctx context.Context, data blob.Store) (p Plugins, tag string, err error) {
	b, tag, err := blob.ReadAll(ctx, data, pluginsFile, maxConfig)
	if errors.Is(err, blob.ErrNotFound) {
		return p, "", nil
	} else if err != nil {
		return p, "", err
	}
	if err := decode(pluginsFile, b, &p); err != nil {
		return p, "", err
	}
	return p, tag, p.Git.check(true)
}

// SecretRefs lists the references a start needs, so that `sec` ones can be
// supplied before the server runs.
func SecretRefs(ctx context.Context, opt Options) ([]secretref.Ref, error) {
	cfg, err := readConfig(ctx, opt)
	if err != nil {
		return nil, err
	}
	p, _, err := loadPlugins(ctx, opt.Data)
	if err != nil {
		return nil, err
	}
	var texts []string
	if cfg.Tokens != nil {
		texts = append(texts, cfg.Tokens.Read, cfg.Tokens.Admin)
	}
	g, _ := merged(cfg, p)
	for _, l := range g.Hosts {
		texts = append(texts, l.Login)
	}
	var out []secretref.Ref
	for _, t := range texts {
		if r, err := secretref.Parse(t); err == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// noConfig is server.yaml when a container has none: its two tokens come from
// the environment, and which repos are allowed is set on the Settings page.
const noConfig = "tokens: {read: '${env:CTX_READ_TOKEN}', admin: '${env:CTX_ADMIN_TOKEN}'}"

func readConfig(ctx context.Context, opt Options) (*Config, error) {
	var b []byte
	var err error
	if opt.Bucket {
		b, _, err = blob.ReadAll(ctx, opt.Data, configFile, maxConfig)
	} else {
		b, err = os.ReadFile(filepath.Join(opt.Root, configFile))
	}
	missing := errors.Is(err, blob.ErrNotFound) || errors.Is(err, os.ErrNotExist)
	switch {
	case missing && opt.Image && (opt.Bucket || os.Getenv("CTX_READ_TOKEN")+os.Getenv("CTX_ADMIN_TOKEN") != ""):
		b = []byte(noConfig)
	case missing && opt.Image:
		b = nil // a folder of its own: tokens are made on the first start
	case missing && opt.Bucket:
		return nil, fmt.Errorf("there is no %s in %s", configFile, opt.Data)
	case err != nil && opt.Bucket:
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("cannot read %s", filepath.Join(opt.Root, configFile))
	}
	c, err := parseConfig(b)
	if err == nil && c.Listen == "" {
		c.Listen = "127.0.0.1:4747"
		if opt.Image { // this machine only would reach nobody; hosts such as Railway choose the port
			c.Listen = "0.0.0.0:" + cmp.Or(os.Getenv("PORT"), "4747")
		}
	}
	return c, err
}
