package host

import (
	"context"
	"strings"
)

// detectOnly is a host with no verified fake-model path: it reports what is installed and which
// capability words its --help shows, and refuses to Prepare. No support is claimed.
type detectOnly struct {
	name, bin, status, reason, wire, headless string
	helpArgs                                  []string
	words                                     []string
	paths                                     []string // relative to the real home, for the tripwire
}

func (d detectOnly) Name() string { return d.name }

func (d detectOnly) Detect(ctx context.Context) Capability {
	c := Capability{Name: d.name, Status: d.status, Reason: d.reason, Wire: d.wire, Headless: d.headless}
	detect(ctx, &c, d.bin)
	if !c.Installed {
		return c
	}
	if out, ok := probe(ctx, d.bin, d.helpArgs...); ok {
		l := strings.ToLower(out)
		for _, w := range d.words {
			if strings.Contains(l, strings.ToLower(w)) {
				c.Flags = append(c.Flags, w)
			}
		}
	}
	return c
}

func (d detectOnly) Prepare(*Env, string) (Launch, error) { return Launch{}, ErrNotSupported }

func (d detectOnly) RealConfigPaths(home string) []string {
	var out []string
	for _, p := range d.paths {
		out = append(out, home+"/"+p)
	}
	return out
}

var helpWords = []string{"base-url", "base_url", "endpoint", "proxy", "api-key", "--print", "-p,", "output-format", "headless", "offline", "provider", "login"}

// Devin: blocked per the research (no documented or observed base-URL override in the standard CLI; account required).
func Devin() Adapter {
	return detectOnly{name: "devin", bin: "devin", status: Unverified,
		reason: "no fake-model path: the login gate comes before any model call. Measured 2026-12-06 on 3000.16.16 in an isolated HOME: with the binary's dev-provider variables (DEVIN_DEV_API_PROVIDER, OPENAI_API_BASE, DEVIN_API_URL, WINDSURF_API_SERVER_URL pointed at a local logger) it still shows the interactive login picker and calls no model; faking its auth server is out of scope. Hook payloads are covered by the replay-contract fallback",
		wire:   "unknown", headless: "devin -p <prompt> (no JSON output; --export gives ATIF)",
		helpArgs: []string{"--help"}, words: helpWords, paths: []string{".config/devin/config.json"}}
}
