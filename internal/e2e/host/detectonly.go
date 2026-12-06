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
		reason: "no fake-model path: no documented or observed base-URL override in the standard CLI and an account is required (research 2026-12-06); keep the free-plan real-host run and replay recorded hook payloads",
		wire:   "unknown", headless: "devin -p <prompt> (no JSON output; --export gives ATIF)",
		helpArgs: []string{"--help"}, words: helpWords, paths: []string{".config/devin/config.json"}}
}

// Agy is the Antigravity CLI installed here (see Detect for the version).
func Agy() Adapter {
	return detectOnly{name: "agy", bin: "agy", status: Unverified,
		reason: "installed; headless print mode exists (--print / --output-format stream-json) but --help shows no base-URL, proxy or endpoint setting, so no fake-model path is known; not run",
		wire:   "unknown (Google backend)", headless: "agy -p <prompt> --output-format stream-json",
		helpArgs: []string{"--help"}, words: helpWords}
}

// Grok is the Grok Build CLI installed here (see Detect for the version).
func Grok() Adapter {
	return detectOnly{name: "grok", bin: "grok", status: Unverified,
		reason: "installed (Grok Build TUI, ~/.grok); a headless mode exists (--max-turns, --json-schema, --memory-flush) but no base-URL setting was found in --help; not run",
		wire:   "unknown (xAI backend)", headless: "grok <prompt> (headless flags in --help)",
		helpArgs: []string{"--help"}, words: helpWords}
}
