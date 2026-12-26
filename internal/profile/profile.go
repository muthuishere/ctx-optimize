// Package profile reads and edits ~/ctxoptimize/profiles.yaml: which server a
// lookup asks (ADR 2026-12-26-query-server). "local" is built in and always
// the default.
package profile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/muthuishere/ctx-optimize/internal/secretref"
)

const (
	FileName       = "profiles.yaml"
	Local          = "local"
	DefaultTimeout = 3 * time.Second
)

type Profile struct {
	URL     string        `yaml:"url"`
	Token   string        `yaml:"token"` // a ${where:NAME} reference
	Timeout time.Duration `yaml:"timeout,omitempty"`
}

type File struct {
	Profiles map[string]Profile `yaml:"profiles"`
	For      map[string]string  `yaml:"profile_for"` // repo id -> profile
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func path(root string) string { return filepath.Join(root, FileName) }

// Load returns an empty File when there is none.
func Load(root string) (*File, error) {
	data, err := os.ReadFile(path(root))
	if errors.Is(err, fs.ErrNotExist) {
		return &File{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("%s cannot be read", path(root))
	}
	return parse(root, data)
}

func parse(root string, data []byte) (*File, error) {
	f := &File{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %s", path(root), yamlError(err))
	}
	for n, p := range f.Profiles {
		if err := check(n, p); err != nil {
			return nil, fmt.Errorf("%s: %w", path(root), err)
		}
	}
	for repo, n := range f.For {
		if _, ok := f.Profiles[n]; !ok && n != Local {
			return nil, fmt.Errorf("%s: profile_for: %s uses profile %q, which is not defined", path(root), repo, n)
		}
	}
	return f, nil
}

var lineRe = regexp.MustCompile(`line \d+`)

// yamlError keeps the line number and drops the text: yaml errors quote the
// file, and someone may have pasted a token into it.
func yamlError(err error) string {
	if l := lineRe.FindString(err.Error()); l != "" {
		return "not valid at " + l + " (known: profiles with url, token, timeout; profile_for)"
	}
	return "not valid YAML"
}

func check(name string, p Profile) error {
	if name == Local {
		return errors.New("local is built in and cannot be redefined")
	}
	if !nameRe.MatchString(name) {
		return fmt.Errorf("%q is not a usable profile name (letters, digits, . _ -)", name)
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("profile %s: url must look like https://host[:port][/path], without a login in it", name)
	}
	if _, err := secretref.Parse(p.Token); err != nil {
		return fmt.Errorf("profile %s: token: %w", name, err)
	}
	if p.Timeout < 0 {
		return fmt.Errorf("profile %s: timeout must be positive", name)
	}
	return nil
}

// Check says what is wrong with a profile before it is saved.
func Check(name string, p Profile) error { return check(name, p) }

// ClearText reports whether the token would cross a network unencrypted.
func (p Profile) ClearText() bool {
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "http" || u.Hostname() == "localhost" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip == nil || !ip.IsLoopback()
}

// Add defines or replaces a profile; Remove also forgets the repos using it.
func Add(root, name string, p Profile) error {
	if err := check(name, p); err != nil {
		return err
	}
	return change(root, func(doc *yaml.Node) error {
		m := child(doc, "profiles")
		if old := get(m, name); old != nil && old.Kind == yaml.MappingNode {
			put(old, "url", p.URL)
			put(old, "token", p.Token)
			if p.Timeout > 0 {
				put(old, "timeout", p.Timeout.String())
			}
			return nil
		}
		var n yaml.Node
		if err := n.Encode(p); err != nil {
			return err
		}
		set(m, name, &n)
		return nil
	})
}

func Remove(root, name string) error {
	return change(root, func(doc *yaml.Node) error {
		if !drop(child(doc, "profiles"), func(k, _ string) bool { return k == name }) {
			return fmt.Errorf("no profile %q", name)
		}
		drop(child(doc, "profile_for"), func(_, v string) bool { return v == name })
		return nil
	})
}

// Use makes repo ask profile name from now on; local forgets the choice.
func Use(root, repo, name string) error {
	f, err := Load(root)
	if err != nil {
		return err
	}
	if _, ok := f.Profiles[name]; !ok && name != Local {
		return fmt.Errorf("no profile %q; add it with: ctx-optimize profile login %s https://...", name, name)
	}
	if name == Local && f.For[repo] == "" {
		return nil
	}
	return change(root, func(doc *yaml.Node) error {
		m := child(doc, "profile_for")
		if name == Local {
			drop(m, func(k, _ string) bool { return k == repo })
		} else {
			put(m, repo, name)
		}
		return nil
	})
}

// change edits the YAML tree, so comments and unrelated lines stay, and checks
// the result before it replaces the file.
func change(root string, edit func(doc *yaml.Node) error) error {
	data, err := os.ReadFile(path(root))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s cannot be read", path(root))
	}
	if _, err := parse(root, data); err != nil {
		return err
	}
	var top yaml.Node
	if err := yaml.Unmarshal(data, &top); err != nil {
		return fmt.Errorf("%s: %s", path(root), yamlError(err))
	}
	if len(top.Content) == 0 || top.Content[0].Kind != yaml.MappingNode {
		top = yaml.Node{Kind: yaml.DocumentNode, HeadComment: top.HeadComment, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	doc := top.Content[0]
	if err := edit(doc); err != nil {
		return err
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(&top), enc.Close()); err != nil {
		return err
	}
	if _, err := parse(root, out.Bytes()); err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	target := path(root)
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = real // a dotfiles link stays a link
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".profiles-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(out.Bytes())
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

func get(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func set(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
}

func put(m *yaml.Node, key, val string) {
	if n := get(m, key); n != nil && n.Kind == yaml.ScalarNode {
		n.SetString(val)
		return
	}
	n := &yaml.Node{}
	n.SetString(val)
	set(m, key, n)
}

func child(m *yaml.Node, key string) *yaml.Node {
	n := get(m, key)
	if n == nil || n.Kind != yaml.MappingNode {
		n = &yaml.Node{Kind: yaml.MappingNode}
		set(m, key, n)
	}
	n.Style = 0
	return n
}

func drop(m *yaml.Node, match func(k, v string) bool) (dropped bool) {
	var keep []*yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		if match(m.Content[i].Value, m.Content[i+1].Value) {
			dropped = true
			continue
		}
		keep = append(keep, m.Content[i], m.Content[i+1])
	}
	m.Content = keep
	return dropped
}

// RepoID turns a git address into host/owner/repo, the same for https and ssh
// forms. A login or port in the address is left out. "" when it is not one.
func RepoID(origin string) string {
	s := strings.TrimSpace(origin)
	var host, p string
	if i := strings.Index(s, "://"); i >= 0 {
		switch s[:i] {
		case "https", "http", "ssh", "git", "git+ssh":
		default:
			return ""
		}
		host, p, _ = strings.Cut(s[i+3:], "/")
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			host = host[at+1:]
		}
		host, _, _ = strings.Cut(host, ":")
	} else { // git@host:owner/repo, or host/owner/repo
		c, sl := strings.IndexByte(s, ':'), strings.IndexByte(s, '/')
		switch {
		case c > 0 && (sl < 0 || c < sl):
			host, p = s[:c], s[c+1:]
			if at := strings.LastIndexByte(host, '@'); at >= 0 {
				host = host[at+1:]
			}
		case sl > 0:
			host, p = s[:sl], s[sl+1:]
		}
	}
	id := strings.ToLower(host) + "/" + strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	if !ValidRepoID(id) {
		return ""
	}
	return id
}

var (
	hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	partRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
)

// ValidRepoID: a dotted host and at least two plain path parts, so an id is
// always safe as a folder and as an object name.
func ValidRepoID(id string) bool {
	parts := strings.Split(id, "/")
	if len(parts) < 3 || len(parts) > 8 || len(id) > 200 || !hostRe.MatchString(parts[0]) {
		return false
	}
	for _, p := range parts[1:] {
		if !partRe.MatchString(p) || strings.HasSuffix(p, ".") || strings.HasSuffix(strings.ToLower(p), ".git") {
			return false
		}
	}
	return true
}
