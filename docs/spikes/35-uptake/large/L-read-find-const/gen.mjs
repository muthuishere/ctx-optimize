// Deterministic seed for L-read-find-const: a layered config package (defaults, profile chain with mixins and a late
// hotfix, simulated env overrides, computed clamp) spread over ~35 files. node gen.mjs <outdir> [--ref] (--ref ignored).
import { mkdirSync, writeFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { spawnSync } from 'node:child_process';
const out = process.argv[2];
const w = (p, s) => { mkdirSync(dirname(join(out, p)), { recursive: true }); writeFileSync(join(out, p), s); };

w('config/types.go', `// Package config resolves the effective runtime settings of a deployment profile.
//
// Resolution order, lowest to highest precedence:
//
//  1. built-in defaults (defaults.go)
//  2. the profile's layers: parent chain, then mixins, then the profile itself
//     (profile_*.go register profiles from init functions)
//  3. environment overrides (env.go), subject to the profile's env mode
//  4. computed limits (clamp.go)
package config

// RetrySettings controls outbound retries.
type RetrySettings struct {
	MaxRetries    int // attempts after the first one
	BackoffBaseMs int // base delay between attempts
	RetryBudgetMs int // total time the retries may consume
}

// NetSettings controls connections.
type NetSettings struct {
	TimeoutMs int
	MaxConns  int
}

// CacheSettings controls the response cache.
type CacheSettings struct {
	TTLSeconds int
	MaxEntries int
}

// Settings is the resolved configuration of one profile.
type Settings struct {
	Retry RetrySettings
	Net   NetSettings
	Cache CacheSettings
}
`);

w('config/defaults.go', `package config

// defaultSettings returns the built-in baseline every profile starts from.
func defaultSettings() Settings {
	return Settings{
		Retry: RetrySettings{MaxRetries: 3, BackoffBaseMs: 200, RetryBudgetMs: 2000},
		Net:   NetSettings{TimeoutMs: 3000, MaxConns: 64},
		Cache: CacheSettings{TTLSeconds: 300, MaxEntries: 1024},
	}
}
`);

w('config/legacy.go', `package config

// legacyMaxRetries is the retry count of the pre-2.0 command line client.
//
// Deprecated: nothing in this module reads it any more; it is kept so the old
// client can still be built from this tree.
const legacyMaxRetries = 12

// legacyEnvPrefix was the environment prefix before profiles existed.
const legacyEnvPrefix = "CLIENT_"
`);

w('config/keys.go', `package config

import "fmt"

// Setting keys, as used in profile definitions and environment variable names.
const (
	KeyRetryMax       = "retry.max"
	KeyRetryBackoffMs = "retry.backoff_ms"
	KeyRetryBudgetMs  = "retry.budget_ms"
	KeyNetTimeoutMs   = "net.timeout_ms"
	KeyNetMaxConns    = "net.max_conns"
	KeyCacheTTL       = "cache.ttl_seconds"
)

// knownKeys lists every key in a stable order.
var knownKeys = []string{
	KeyRetryMax, KeyRetryBackoffMs, KeyRetryBudgetMs,
	KeyNetTimeoutMs, KeyNetMaxConns, KeyCacheTTL,
}

// setKey stores v under key in s.
func setKey(s *Settings, key string, v int) error {
	switch key {
	case KeyRetryMax:
		s.Retry.MaxRetries = v
	case KeyRetryBackoffMs:
		s.Retry.BackoffBaseMs = v
	case KeyRetryBudgetMs:
		s.Retry.RetryBudgetMs = v
	case KeyNetTimeoutMs:
		s.Net.TimeoutMs = v
	case KeyNetMaxConns:
		s.Net.MaxConns = v
	case KeyCacheTTL:
		s.Cache.TTLSeconds = v
	default:
		return fmt.Errorf("config: unknown key %q", key)
	}
	return nil
}

// getKey reads key from s.
func getKey(s Settings, key string) (int, error) {
	switch key {
	case KeyRetryMax:
		return s.Retry.MaxRetries, nil
	case KeyRetryBackoffMs:
		return s.Retry.BackoffBaseMs, nil
	case KeyRetryBudgetMs:
		return s.Retry.RetryBudgetMs, nil
	case KeyNetTimeoutMs:
		return s.Net.TimeoutMs, nil
	case KeyNetMaxConns:
		return s.Net.MaxConns, nil
	case KeyCacheTTL:
		return s.Cache.TTLSeconds, nil
	}
	return 0, fmt.Errorf("config: unknown key %q", key)
}
`);

w('config/profile.go', `package config

import "fmt"

// EnvMode says how environment overrides apply to a profile.
type EnvMode int

const (
	// EnvInherit keeps the mode of the layers below.
	EnvInherit EnvMode = iota
	// EnvAllow honors both profile-specific and global overrides.
	EnvAllow
	// EnvDeny honors only overrides named after the profile itself.
	EnvDeny
)

// profileDef is one registered profile layer.
type profileDef struct {
	Parent string         // applied first, with its own parents
	Mixins []string       // applied after the parent, in order
	Set    map[string]int // this layer's own values
	Env    EnvMode
	Floor  int // minimum MaxRetries enforced after clamping (0 = none)
}

var registry = map[string]*profileDef{}

// register adds a profile. It panics on duplicates so two files cannot
// silently define the same profile.
func register(name string, d profileDef) {
	if _, dup := registry[name]; dup {
		panic(fmt.Sprintf("config: profile %q registered twice", name))
	}
	registry[name] = &d
}

// patch overrides one value of an already registered profile. It exists for
// late hotfixes that must not edit the original definition.
func patch(name, key string, v int) {
	d, ok := registry[name]
	if !ok {
		panic(fmt.Sprintf("config: patch of unknown profile %q", name))
	}
	if d.Set == nil {
		d.Set = map[string]int{}
	}
	d.Set[key] = v
}

// Profiles returns the registered profile names in sorted order.
func Profiles() []string {
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sortStrings(names)
	return names
}
`);

w('config/profile_00_base.go', `package config

func init() {
	register("base", profileDef{
		Set: map[string]int{
			KeyRetryMax:       4,
			KeyRetryBackoffMs: 200,
		},
		Env: EnvAllow,
	})
}
`);
w('config/profile_10_eu.go', `package config

// The eu profile is for the Frankfurt region: slower links, a bigger budget.
func init() {
	register("eu", profileDef{
		Parent: "base",
		Set: map[string]int{
			KeyRetryMax:       6,
			KeyRetryBackoffMs: 300,
			KeyRetryBudgetMs:  2400,
			KeyNetTimeoutMs:   4000,
		},
	})
}
`);
w('config/profile_10_us.go', `package config

func init() {
	register("us", profileDef{
		Parent: "base",
		Set: map[string]int{
			KeyRetryMax:       5,
			KeyRetryBackoffMs: 250,
			KeyRetryBudgetMs:  1800,
		},
	})
}
`);
w('config/profile_20_batch.go', `package config

// batch is a mixin for unattended jobs: generous retries, a tight budget, and
// no environment surprises.
func init() {
	register("batch", profileDef{
		Parent: "base",
		Set: map[string]int{
			KeyRetryMax:      10,
			KeyRetryBudgetMs: 1500,
			KeyNetMaxConns:   16,
		},
		Env:   EnvDeny,
		Floor: 2,
	})
}
`);
w('config/profile_30_eubatch.go', `package config

// eu-batch runs the batch workload from the eu region.
func init() {
	register("eu-batch", profileDef{
		Parent: "eu",
		Mixins: []string{"batch"},
		Set: map[string]int{
			KeyRetryBudgetMs: 1250,
			KeyNetTimeoutMs:  9000,
		},
	})
}
`);
w('config/profile_40_edge.go', `package config

func init() {
	register("edge", profileDef{
		Parent: "us",
		Set: map[string]int{
			KeyRetryMax:     2,
			KeyNetTimeoutMs: 800,
			KeyCacheTTL:     30,
		},
		Env: EnvAllow,
	})
}
`);
w('config/profile_50_usbatch.go', `package config

func init() {
	register("us-batch", profileDef{
		Parent: "us",
		Mixins: []string{"batch"},
		Set: map[string]int{
			KeyRetryMax:       8,
			KeyRetryBackoffMs: 150,
		},
	})
}
`);
w('config/profile_90_hotfix.go', `package config

// Hotfixes applied after every profile is registered (files initialize in
// name order). Keep each patch tied to a ticket.
func init() {
	// OPS-2291: the eu-batch nightly job hammered the upstream; slow its backoff.
	patch("eu-batch", KeyRetryBackoffMs, 250)
	// OPS-2307: us-batch must not retry as hard as plain batch.
	patch("us-batch", KeyRetryMax, 3)
}
`);

w('config/env.go', `package config

import (
	"strconv"
	"strings"
)

// simulatedEnv stands in for the process environment so that resolution is
// deterministic in tests and in the bootstrap tool.
var simulatedEnv = map[string]string{
	"APP_RETRY_MAX":                "9",
	"APP_EU_RETRY_MAX":             "7",
	"APP_BATCH_RETRY_MAX":          "10",
	"APP_EU_BATCH_RETRY_BUDGET_MS": "1100",
	"APP_CACHE_TTL_SECONDS":        "600",
}

func upperKey(s, from string) string {
	return strings.ToUpper(strings.NewReplacer(from, "_").Replace(s))
}

// profileEnvName is the variable that targets exactly one profile.
func profileEnvName(profile, key string) string {
	return "APP_" + upperKey(profile, "-") + "_" + upperKey(key, ".")
}

// globalEnvName is the variable that targets every profile.
func globalEnvName(key string) string {
	return "APP_" + upperKey(key, ".")
}

func lookupEnv(name string) (int, bool) {
	raw, ok := simulatedEnv[name]
	if !ok {
		return 0, false
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return v, true
}

// envOverride returns the override for key under profile. A variable named
// after the profile itself always wins and is always honored; the global
// variable is honored only when mode is EnvAllow. Variables of ancestor or
// mixin profiles are never consulted.
func envOverride(profile, key string, mode EnvMode) (int, bool) {
	if v, ok := lookupEnv(profileEnvName(profile, key)); ok {
		return v, true
	}
	if mode == EnvAllow {
		return lookupEnv(globalEnvName(key))
	}
	return 0, false
}

// applyEnv applies every environment override to s.
func applyEnv(s *Settings, profile string, mode EnvMode) {
	for _, key := range knownKeys {
		if v, ok := envOverride(profile, key, mode); ok {
			_ = setKey(s, key, v)
		}
	}
}
`);

w('config/clamp.go', `package config

// clampRetries keeps MaxRetries within what the retry budget can pay for:
// at most RetryBudgetMs / BackoffBaseMs attempts (integer division). A
// profile floor is applied afterwards so unattended jobs never drop to zero.
func clampRetries(s *Settings, floor int) {
	r := &s.Retry
	if r.BackoffBaseMs > 0 {
		if limit := r.RetryBudgetMs / r.BackoffBaseMs; r.MaxRetries > limit {
			r.MaxRetries = limit
		}
	}
	if r.MaxRetries < floor {
		r.MaxRetries = floor
	}
}
`);

w('config/resolve.go', `package config

import "fmt"

// layerOrder returns the registered layers that make up profile name, lowest
// precedence first: the parent chain, then each mixin (with its own parents),
// then the profile itself. A layer reached twice is applied once, at its
// first position.
func layerOrder(name string) ([]string, error) {
	var order []string
	seen := map[string]bool{}
	active := map[string]bool{}
	var visit func(string) error
	visit = func(n string) error {
		d, ok := registry[n]
		if !ok {
			return fmt.Errorf("config: unknown profile %q", n)
		}
		if seen[n] {
			return nil
		}
		if active[n] {
			return fmt.Errorf("config: profile cycle at %q", n)
		}
		active[n] = true
		if d.Parent != "" {
			if err := visit(d.Parent); err != nil {
				return err
			}
		}
		for _, m := range d.Mixins {
			if err := visit(m); err != nil {
				return err
			}
		}
		active[n] = false
		seen[n] = true
		order = append(order, n)
		return nil
	}
	if err := visit(name); err != nil {
		return nil, err
	}
	return order, nil
}

// Resolve returns the effective settings of profile name.
func Resolve(name string) (Settings, error) {
	order, err := layerOrder(name)
	if err != nil {
		return Settings{}, err
	}
	s := defaultSettings()
	mode := EnvAllow
	floor := 0
	for _, ln := range order {
		d := registry[ln]
		for _, key := range knownKeys {
			if v, ok := d.Set[key]; ok {
				if err := setKey(&s, key, v); err != nil {
					return Settings{}, err
				}
			}
		}
		if d.Env != EnvInherit {
			mode = d.Env
		}
		if d.Floor > floor {
			floor = d.Floor
		}
	}
	applyEnv(&s, name, mode)
	clampRetries(&s, floor)
	return s, nil
}
`);

w('config/util.go', `package config

import "sort"

func sortStrings(xs []string) { sort.Strings(xs) }
`);

w('config/dump.go', `package config

import (
	"fmt"
	"strings"
)

// Dump renders the resolved settings of a profile, one key per line.
func Dump(name string) (string, error) {
	s, err := Resolve(name)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "profile %s\\n", name)
	for _, key := range knownKeys {
		v, _ := getKey(s, key)
		fmt.Fprintf(&b, "  %-18s %d\\n", key, v)
	}
	return b.String(), nil
}
`);

w('config/config_test.go', `package config

import "testing"

func TestBaseProfile(t *testing.T) {
	s, err := Resolve("base")
	if err != nil {
		t.Fatal(err)
	}
	if s.Retry.MaxRetries != 9 || s.Retry.BackoffBaseMs != 200 {
		t.Errorf("base retry = %+v", s.Retry)
	}
}

func TestUnknownProfile(t *testing.T) {
	if _, err := Resolve("nope"); err == nil {
		t.Error("expected an error for an unknown profile")
	}
}

func TestEveryProfileResolves(t *testing.T) {
	for _, name := range Profiles() {
		if _, err := Resolve(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDumpListsKeys(t *testing.T) {
	out, err := Dump("us")
	if err != nil || len(out) == 0 {
		t.Fatalf("Dump(us) = %q, %v", out, err)
	}
}
`);

// ---- filler: independent per-subsystem settings sections ----
const SEC = [
  ['tls', 'TLS', 'terminates and verifies transport security'], ['logging', 'Logging', 'routes and formats log output'],
  ['http', 'HTTP', 'tunes the inbound HTTP server'], ['queue', 'Queue', 'sizes the background job queue'],
  ['metrics', 'Metrics', 'controls metric emission'], ['tracing', 'Tracing', 'controls distributed tracing'],
  ['auth', 'Auth', 'configures token validation'], ['ratelimit', 'RateLimit', 'throttles inbound calls'],
  ['storage', 'Storage', 'selects the blob storage backend'], ['mail', 'Mail', 'configures outbound email'],
  ['scheduler', 'Scheduler', 'drives periodic jobs'], ['feature', 'Feature', 'gates optional features'],
  ['audit', 'Audit', 'records security-relevant events'], ['session', 'Session', 'manages user sessions'],
  ['upload', 'Upload', 'limits file uploads'], ['search', 'Search', 'configures the search index client'],
  ['notify', 'Notify', 'delivers user notifications'], ['locale', 'Locale', 'selects languages and formats'],
  ['health', 'Health', 'configures liveness and readiness probes'], ['export', 'Export', 'controls data exports'],
];
const POOL = [
  { n: 'Enabled', t: 'bool', c: 'master switch' }, { n: 'TimeoutMs', t: 'int', c: 'per-operation timeout' },
  { n: 'Endpoint', t: 'string', c: 'service address' }, { n: 'MaxItems', t: 'int', c: 'upper bound on queued items' },
  { n: 'Label', t: 'string', c: 'human readable label' }, { n: 'Ratio', t: 'float64', c: 'sampling ratio in [0,1]' },
  { n: 'BatchSize', t: 'int', c: 'items handled per round' }, { n: 'Region', t: 'string', c: 'deployment region tag' },
];
SEC.forEach(([id, ty, what], i) => {
  const fields = [0, 1, 2, 3, 4, 5].map(k => ({ ...POOL[(i + k * 3 + (k > 2 ? 1 : 0)) % POOL.length] }));
  // de-duplicate field names deterministically
  const seen = new Set(); fields.forEach(f => { while (seen.has(f.n)) f.n += 'X'; seen.add(f.n); });
  if (id === 'queue') fields[1] = { n: 'MaxRetries', t: 'int', c: 'redeliveries before a job is parked' };
  if (id === 'ratelimit') fields[2] = { n: 'RetryAfterMs', t: 'int', c: 'value of the Retry-After header' };
  const dv = f => f.t === 'bool' ? 'true' : f.t === 'string' ? JSON.stringify((f.n === 'Endpoint' ? 'localhost:' + (8000 + i * 7) : f.n.toLowerCase() + '-' + id)) : f.t === 'float64' ? ((i % 9 + 1) / 10).toFixed(1) : String((i * 37) % 900 + 50);
  const def = f => id === 'queue' && f.n === 'MaxRetries' ? '11' : dv(f);
  const T = ty + 'Settings';
  const chk = f => f.t === 'int' ? `\tif s.${f.n} < 0 {\n\t\tproblems = append(problems, "${f.n} must not be negative")\n\t}${id === 'queue' && f.n === 'MaxRetries' ? `\n\tif s.${f.n} > 20 {\n\t\tproblems = append(problems, "${f.n} above 20 is not supported")\n\t}` : ''}`
    : f.t === 'string' ? `\tif strings.TrimSpace(s.${f.n}) == "" {\n\t\tproblems = append(problems, "${f.n} must not be empty")\n\t}`
    : f.t === 'float64' ? `\tif s.${f.n} < 0 || s.${f.n} > 1 {\n\t\tproblems = append(problems, "${f.n} must be within [0, 1]")\n\t}` : '';
  const mrg = f => f.t === 'bool' ? `\tif o.${f.n} {\n\t\ts.${f.n} = true\n\t}` : f.t === 'string' ? `\tif o.${f.n} != "" {\n\t\ts.${f.n} = o.${f.n}\n\t}` : `\tif o.${f.n} != 0 {\n\t\ts.${f.n} = o.${f.n}\n\t}`;
  const nrm = fields.filter(f => f.t === 'string').map(f => `\ts.${f.n} = strings.TrimSpace(s.${f.n})`).join('\n');
  const fmtv = f => f.t === 'string' ? '%q' : f.t === 'float64' ? '%.2f' : '%v';
  w(`config/section_${id}.go`, `package config

import (
	"fmt"
	"strings"
)

// ${T} ${what}.
//
// It is independent of the retry layering: sections are plain value types
// that bootstrap code embeds where it needs them.
type ${T} struct {
${fields.map(f => `\t${f.n} ${f.t} // ${f.c}`).join('\n')}
}

// default${ty}Settings returns the built-in ${id} section.
func default${ty}Settings() ${T} {
	return ${T}{
${fields.map(f => `\t\t${f.n}: ${def(f)},`).join('\n')}
	}
}

// Validate reports every problem with the section at once.
func (s ${T}) Validate() error {
	var problems []string
${fields.map(chk).filter(Boolean).join('\n')}
	if len(problems) > 0 {
		return fmt.Errorf("${id}: %s", strings.Join(problems, "; "))
	}
	return nil
}

// Merge returns s with every non-zero field of o applied on top.
func (s ${T}) Merge(o ${T}) ${T} {
${fields.map(mrg).join('\n')}
	return s
}

// Normalize trims whitespace from the string fields.
func (s ${T}) Normalize() ${T} {
${nrm || '\t// no string fields'}
	return s
}

// Equal reports whether two sections are identical.
func (s ${T}) Equal(o ${T}) bool { return s == o }

// IsZero reports whether no field is set.
func (s ${T}) IsZero() bool { return s == ${T}{} }

// String renders the section on one line.
func (s ${T}) String() string {
	return fmt.Sprintf("${id}{${fields.map(f => f.n + '=' + fmtv(f)).join(' ')}}", ${fields.map(f => 's.' + f.n).join(', ')})
}

// Fields lists the field names in declaration order.
func (s ${T}) Fields() []string {
	return []string{${fields.map(f => JSON.stringify(f.n)).join(', ')}}
}
`);
});
const g = spawnSync('gofmt', ['-w', out], { encoding: 'utf8' }); if (g.status !== 0) throw new Error('gofmt: ' + g.stderr);
