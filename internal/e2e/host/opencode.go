package host

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/muthuishere/ctx-optimize/internal/e2e"
)

// OpenCode is the OpenCode CLI, proven by the research PoC (2.3.0): a custom provider in an
// isolated XDG config and a private server (without one the CLI attaches to a shared background
// service, research G4): the harness starts it on a reserved port, see Prepare.
type OpenCode struct{}

func (OpenCode) Name() string { return "opencode" }

func (OpenCode) Detect(ctx context.Context) Capability {
	c := Capability{Name: "opencode", Wire: "anthropic-messages",
		BaseURL:  "providers.mock (package anthropic-compatible, settings.baseURL) in XDG_CONFIG_HOME/opencode/opencode.json; its server on a harness-reserved port (opencode serve) + run --server",
		Headless: "opencode serve --port <reserved> & opencode run --server http://127.0.0.1:<reserved> --auto --format json -m mock/mock-model <prompt>",
		Reason:   "real binary ran against the fake model with a dummy key (research PoC; re-proven by ctx-e2e runs). main has no OpenCode compression adapter"}
	detect(ctx, &c, "opencode")
	deriveStatus(&c)
	return c
}

func (OpenCode) Prepare(e *Env, prompt string) (Launch, error) {
	dir := filepath.Join(e.XDGConfig, "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Launch{}, err
	}
	path := filepath.Join(dir, "opencode.json")
	cfg := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	provs, _ := cfg["providers"].(map[string]any)
	if provs == nil {
		provs = map[string]any{}
	}
	provs["mock"] = map[string]any{
		"package":  "@opencode/ai/providers/anthropic-compatible",
		"settings": map[string]any{"baseURL": e.ModelURL + "/v1", "apiKey": e2e.DummyKey},
		"models":   map[string]any{"mock-model": map[string]any{"name": "mock-model"}},
	}
	cfg["providers"], cfg["update"] = provs, "disable"
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return Launch{}, err
	}
	port, err := freePort()
	if err != nil {
		return Launch{}, err
	}
	env := e.Base()
	env["OPENCODE_DISABLE_AUTOUPDATE"], env["OPENCODE_DISABLE_MODELS_FETCH"] = "1", "1"
	// the served server demands a password; a fresh random one per run, shared by server and client,
	// lives only in this process tree (it guards a throwaway loopback server, nothing else)
	pw := make([]byte, 18)
	if _, err := rand.Read(pw); err != nil {
		return Launch{}, err
	}
	env["OPENCODE_SERVER_PASSWORD"] = hex.EncodeToString(pw)
	env["OPENCODE_PASSWORD"] = env["OPENCODE_SERVER_PASSWORD"]
	// "run --standalone" starts its private server on a random loopback port, which the network
	// sandbox (rightly) blocks; so the harness starts that server itself on a port it chose, lets
	// the sandbox allow exactly that port, and points "run" at it.
	return Launch{
		Argv: []string{"sh", "-c", openCodeServed, "opencode-e2e", strconv.Itoa(port), prompt},
		Env:  env, Dir: e.Proj, ParseUsage: parseOpenCodeUsage,
		LoopbackPorts: []int{port},
	}, nil
}

// openCodeServed: $1 = port, $2 = prompt. The server's logs go to stderr (stdout is run's JSON).
const openCodeServed = `opencode serve --hostname 127.0.0.1 --port "$1" >&2 &
srv=$!
i=0
until curl -s -o /dev/null "http://127.0.0.1:$1/"; do
  i=$((i+1)); if [ $i -gt 150 ]; then echo "opencode serve did not come up on port $1" >&2; kill $srv; exit 70; fi
  sleep 0.1
done
opencode run --server "http://127.0.0.1:$1" --auto --format json -m mock/mock-model "$2"
rc=$?
kill $srv 2>/dev/null; wait $srv 2>/dev/null
exit $rc`

// KnownEgress: OpenCode's built-in local-provider discovery dials these loopback origins at every
// start (measured under the egress guard, 2026-12-06, ctx-optimize0test; the origins are literals
// in the 2.3.0 binary: opencode.provider.lmstudio / ollama / vllm). No setting turns it off
// (enabled_providers only gates use). The sandbox blocks all three.
func (OpenCode) KnownEgress() []KnownEgress {
	d := func(port, provider string) KnownEgress {
		return KnownEgress{Kind: EgressLoopback, Target: "localhost:" + port, MinVersion: "2.3.0", MaxVersion: "2.3.0",
			Reason: "built-in " + provider + " discovery probes http://127.0.0.1:" + port + " at start; no switch (measured 2026-12-06)"}
	}
	return []KnownEgress{d("1234", "LM Studio"), d("11434", "Ollama"), d("8000", "vLLM")}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Volatile: OpenCode appends "full output saved to <data>/shell/<project hash>/sh_<random>.out";
// a background subagent's result names its session ("sessionID: ses_<random>").
func (OpenCode) Volatile() []*regexp.Regexp {
	return []*regexp.Regexp{regexp.MustCompile(`shell/[0-9a-f]+/sh_[0-9A-Za-z]+\.out`), regexp.MustCompile(`ses_[0-9A-Za-z]{8,}`)}
}

func (OpenCode) RealConfigPaths(home string) []string {
	p := []string{filepath.Join(home, ".config", "opencode")}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		p = append(p, filepath.Join(x, "opencode"))
	}
	if d := os.Getenv("OPENCODE_CONFIG_DIR"); d != "" {
		p = append(p, d)
	}
	if f := os.Getenv("OPENCODE_CONFIG"); f != "" {
		p = append(p, f)
	}
	return p
}

func parseOpenCodeUsage(out []byte) HostUsage {
	var u HostUsage
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var cost float64
	for sc.Scan() {
		var ev struct {
			Type string `json:"type"`
			Part struct {
				Cost   float64 `json:"cost"`
				Tokens struct {
					In  int `json:"input"`
					Out int `json:"output"`
				} `json:"tokens"`
			} `json:"part"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "step_finish" {
			u.Found = true
			u.In += ev.Part.Tokens.In
			u.Out += ev.Part.Tokens.Out
			cost += ev.Part.Cost
		}
	}
	if u.Found {
		u.CostUSD = &cost
	}
	return u
}

var _ = fmt.Sprintf
