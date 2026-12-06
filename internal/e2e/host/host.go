// Package host holds the host adapters (how to configure and launch each coding-agent CLI against
// a local fake model inside an isolated root), capability detection, the isolation tripwire and
// the process runner.
package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Status of a host in the capability matrix. Nothing is "verified" until a run proved it.
const (
	Verified   = "verified"   // an adapter exists and a run against the fake model passed
	Unverified = "unverified" // installed, no adapter (or an adapter not yet proven)
	Blocked    = "blocked"    // a documented/observed reason it cannot run on a fake model
	Missing    = "missing"    // not installed
)

// ErrNotSupported is returned by Prepare for detect-only hosts.
var ErrNotSupported = errors.New("host: no verified fake-model path for this host")

// Capability is one row of the capability matrix.
type Capability struct {
	Name      string   `json:"name"`
	Binary    string   `json:"binary,omitempty"`
	Version   string   `json:"version,omitempty"`
	Installed bool     `json:"installed"`
	Status    string   `json:"status"`
	Reason    string   `json:"reason"`
	Wire      string   `json:"wire,omitempty"`       // the protocol the fake model must speak
	BaseURL   string   `json:"base_url,omitempty"`   // how the host is pointed at the fake model
	Headless  string   `json:"headless,omitempty"`   // the non-interactive invocation
	Flags     []string `json:"flags_seen,omitempty"` // capability words found in --help (detect-only hosts)
}

// Env is one run's isolated world. Every path is under Root.
type Env struct {
	Root        string
	Home        string
	Proj        string
	Tmp         string
	XDGConfig   string
	XDGData     string
	XDGState    string
	XDGCache    string
	ClaudeDir   string
	CodexHome   string
	CopilotHome string

	// Extra is project-specific environment a setup hook wants in EVERY process of the run (host
	// included), e.g. a pinned store directory. It is merged into Base().
	Extra map[string]string

	ModelURL string // http://127.0.0.1:PORT of the proxy (no path)
	DenyURL  string // deny-all forward proxy, optional
	PathEnv  string // PATH given to children
}

// NewEnv creates a fresh isolated root under parent (os.TempDir() when empty).
func NewEnv(parent string) (*Env, error) {
	if parent == "" {
		parent = os.TempDir()
	}
	root, err := os.MkdirTemp(parent, "ctxe2e-")
	if err != nil {
		return nil, err
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	e := &Env{Root: root}
	e.Home = filepath.Join(root, "home")
	e.Proj = filepath.Join(root, "proj")
	e.Tmp = filepath.Join(root, "tmp")
	e.XDGConfig = filepath.Join(root, "xdg", "config")
	e.XDGData = filepath.Join(root, "xdg", "data")
	e.XDGState = filepath.Join(root, "xdg", "state")
	e.XDGCache = filepath.Join(root, "xdg", "cache")
	e.ClaudeDir = filepath.Join(root, "claude")
	e.CodexHome = filepath.Join(e.Home, ".codex")
	e.CopilotHome = filepath.Join(e.Home, ".copilot")
	e.PathEnv = os.Getenv("PATH")
	for _, d := range []string{e.Home, e.Proj, e.Tmp, e.XDGConfig, e.XDGData, e.XDGState, e.XDGCache, e.ClaudeDir, e.CodexHome, e.CopilotHome} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// Remove deletes the root (only if it still looks like one of ours).
func (e *Env) Remove() error {
	if !strings.HasPrefix(filepath.Base(e.Root), "ctxe2e-") {
		return fmt.Errorf("host: refusing to remove %q: not a ctxe2e root", e.Root)
	}
	return os.RemoveAll(e.Root)
}

// Inside reports whether p is under the root (used to refuse a pin outside it).
func (e *Env) Inside(p string) bool {
	if p == "" {
		return false
	}
	rel, err := filepath.Rel(e.Root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Base is the ONLY environment a child ever gets (before adapter additions): an allowlist, with
// every host's home pinned inside the root. Nothing is inherited from the caller except PATH.
func (e *Env) Base() map[string]string {
	m := map[string]string{
		"PATH": e.PathEnv, "HOME": e.Home, "TMPDIR": e.Tmp, "TERM": "dumb", "LANG": "C.UTF-8", "NO_COLOR": "1",
		"XDG_CONFIG_HOME": e.XDGConfig, "XDG_DATA_HOME": e.XDGData, "XDG_STATE_HOME": e.XDGState, "XDG_CACHE_HOME": e.XDGCache,
		"CLAUDE_CONFIG_DIR": e.ClaudeDir, "CODEX_HOME": e.CodexHome, "COPILOT_HOME": e.CopilotHome,
	}
	for k, v := range e.Extra {
		m[k] = v
	}
	if e.DenyURL != "" {
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "all_proxy"} {
			m[k] = e.DenyURL
		}
		m["NO_PROXY"] = "127.0.0.1,localhost"
		m["no_proxy"] = "127.0.0.1,localhost"
	}
	return m
}

// HostUsage is the token usage and cost a host reported in its own machine-readable output.
type HostUsage struct {
	Found   bool     `json:"found"`
	In      int      `json:"in"`
	Out     int      `json:"out"`
	CostUSD *float64 `json:"cost_usd,omitempty"`
}

// Launch is what Prepare returns: how to run the host.
type Launch struct {
	Argv       []string
	Env        map[string]string
	Dir        string
	ParseUsage func(stdout []byte) HostUsage
	// LoopbackPorts are loopback ports of the host's own (a server it starts itself, on a port the
	// adapter chose) that the network sandbox must let it reach; nothing else on loopback is.
	LoopbackPorts []int
}

// Adapter is one host.
type Adapter interface {
	Name() string
	Detect(ctx context.Context) Capability
	// Prepare writes the isolated provider config and returns the launch. prompt is the user prompt.
	Prepare(e *Env, prompt string) (Launch, error)
	// RealConfigPaths are the owner's real config files/dirs the tripwire must see unchanged.
	RealConfigPaths(realHome string) []string
}

// Volatiler is optionally implemented by an adapter whose host prints run-specific values inside
// its tool results; the patterns are normalised away before tool results are recorded or compared.
type Volatiler interface{ Volatile() []*regexp.Regexp }

// All returns every adapter, verified ones first.
func All() []Adapter {
	return []Adapter{Claude{}, Codex{}, Copilot{}, OpenCode{}, Grok{}, Agy{}, Devin()}
}

// ByName finds an adapter.
func ByName(n string) (Adapter, bool) {
	for _, a := range All() {
		if a.Name() == n {
			return a, true
		}
	}
	return nil, false
}

// Names lists adapter names, sorted.
func Names() []string {
	var out []string
	for _, a := range All() {
		out = append(out, a.Name())
	}
	sort.Strings(out)
	return out
}
