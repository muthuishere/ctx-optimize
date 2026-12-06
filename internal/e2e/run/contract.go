package run

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
)

// ContractSchema is the first field of every contract file.
const ContractSchema = "e2e.contract/v1"

// Contract is the replay-contract fallback for a host that cannot run on a fake model (Devin, and
// any host whose payload shape is only known from a capture): a recorded hook payload is piped
// into the command under test and its output contract is asserted. The payload is a JSON
// template: any string value may use ${ROOT} (the run's temp root), ${LINES:N} (the text
// "1\n2\n...N\n") and ${UUID:n} (a stable fake UUID), so a captured shape stays readable and small.
type Contract struct {
	Schema      string         `json:"schema"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Host        string         `json:"host"`         // the host the payload shape was captured from
	HostVersion string         `json:"host_version"` // the version it was captured on (payloads carry none themselves)
	Event       string         `json:"event"`
	Setup       []string       `json:"setup,omitempty"`
	Argv        []string       `json:"argv"`    // the command under test; argv[0] is resolved on the PATH the setup hooks built
	Payload     map[string]any `json:"payload"` // JSON template, see above
	Expect      ContractExpect `json:"expect"`
}

// ContractExpect are the assertions of a contract.
type ContractExpect struct {
	Note           string      `json:"note,omitempty"` // e.g. "known gap: ..."
	ExitCode       *int        `json:"exit_code,omitempty"`
	StdoutEmpty    *bool       `json:"stdout_empty,omitempty"`
	StdoutMaxBytes *int        `json:"stdout_max_bytes,omitempty"`
	StdoutJSON     []JSONCheck `json:"stdout_json,omitempty"`
	Checks         []string    `json:"checks,omitempty"`
}

// JSONCheck asserts on one dotted path of the command's JSON stdout.
type JSONCheck struct {
	Path     string `json:"path"`
	Equals   string `json:"equals,omitempty"`
	Contains string `json:"contains,omitempty"`
	MaxBytes *int   `json:"max_bytes,omitempty"`
}

// ParseContract decodes and validates a contract.
func ParseContract(b []byte) (Contract, error) {
	var c Contract
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("contract: %v", err)
	}
	if !strings.HasPrefix(c.Schema, "e2e.contract/v1") {
		return c, fmt.Errorf("contract %q: unsupported schema %q (this reader understands %s)", c.Name, c.Schema, ContractSchema)
	}
	if c.Name == "" || c.Host == "" || c.HostVersion == "" || c.Event == "" || len(c.Argv) == 0 || c.Payload == nil {
		return c, fmt.Errorf("contract %q: name, host, host_version, event, argv and payload are all required", c.Name)
	}
	return c, nil
}

// LoadContracts reads every *.json at the top of fsys.
func LoadContracts(fsys fs.FS) ([]Contract, error) {
	ents, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []Contract
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, _ := fs.ReadFile(fsys, e.Name())
		c, err := ParseContract(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", e.Name(), err)
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

var linesRe = regexp.MustCompile(`\$\{LINES:(\d+)\}`)
var uuidTplRe = regexp.MustCompile(`\$\{UUID:(\d+)\}`)

// ExpandPayload renders the template into the JSON bytes piped to the command.
func ExpandPayload(p map[string]any, root string) ([]byte, error) {
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			x = strings.ReplaceAll(x, "${ROOT}", root)
			x = uuidTplRe.ReplaceAllStringFunc(x, func(m string) string {
				n, _ := strconv.Atoi(uuidTplRe.FindStringSubmatch(m)[1])
				return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
			})
			return linesRe.ReplaceAllStringFunc(x, func(m string) string {
				n, _ := strconv.Atoi(linesRe.FindStringSubmatch(m)[1])
				var sb strings.Builder
				for i := 1; i <= n; i++ {
					sb.WriteString(strconv.Itoa(i))
					sb.WriteByte('\n')
				}
				return sb.String()
			})
		case map[string]any:
			o := map[string]any{}
			for k, e := range x {
				o[k] = walk(e)
			}
			return o
		case []any:
			o := make([]any, len(x))
			for i, e := range x {
				o[i] = walk(e)
			}
			return o
		}
		return v
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(walk(p))
	return buf.Bytes(), err
}

// ContractResult is the outcome of one contract.
type ContractResult struct {
	Contract    string   `json:"contract"`
	Host        string   `json:"host"`
	HostVersion string   `json:"host_version"`
	Event       string   `json:"event"`
	Pass        bool     `json:"pass"`
	Note        string   `json:"note,omitempty"`
	Failures    []string `json:"failures,omitempty"`
	ExitCode    int      `json:"exit_code"`
	StdoutBytes int      `json:"stdout_bytes"`
	StdoutHead  string   `json:"stdout_head,omitempty"`
}

func jsonPath(v any, path string) (any, bool) {
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

// RunContract pipes the payload into the command in an isolated root and evaluates the contract.
// It launches no host: only the command under test.
func RunContract(ctx context.Context, c Contract, opt Options) ContractResult {
	res := ContractResult{Contract: c.Name, Host: c.Host, HostVersion: c.HostVersion, Event: c.Event, Note: c.Expect.Note}
	fail := func(f string, a ...any) { res.Failures = append(res.Failures, fmt.Sprintf(f, a...)) }
	ad, _ := host.ByName(c.Host)
	env, err := host.NewEnv(opt.TmpParent)
	if err != nil {
		fail("isolated root: %v", err)
		return res
	}
	if !opt.Keep {
		defer env.Remove()
	}
	home, _ := os.UserHomeDir()
	paths := host.StandardGuardPaths()
	if opt.Registry != nil && opt.Registry.GuardPaths != nil {
		paths = append(paths, opt.Registry.GuardPaths(home)...)
	}
	trip := host.NewTripwire(paths)
	sctx := &SetupCtx{Env: env, Adapter: ad, Exec: func(extra map[string]string, argv ...string) host.Result {
		e := env.Base()
		for k, v := range extra {
			e[k] = v
		}
		return host.Exec(ctx, host.Cmd{Argv: argv, Env: e, Dir: env.Proj, Timeout: 60 * time.Second})
	}}
	for _, name := range c.Setup {
		fn, ok := lookupSetup(opt.Registry, name)
		if !ok {
			fail("setup hook %q is not registered", name)
			return res
		}
		if err := fn(ctx, sctx); err != nil {
			fail("setup %q: %v", name, err)
			return res
		}
	}
	payload, err := ExpandPayload(c.Payload, env.Root)
	if err != nil {
		fail("payload: %v", err)
		return res
	}
	hr := host.Exec(ctx, host.Cmd{Argv: c.Argv, Env: env.Base(), Dir: env.Proj, Timeout: 30 * time.Second, Stdin: string(payload)})
	res.ExitCode, res.StdoutBytes = hr.ExitCode, len(hr.Stdout)
	if len(hr.Stdout) > 0 {
		res.StdoutHead = head(string(hr.Stdout), 200)
	}
	e := c.Expect
	want := 0
	if e.ExitCode != nil {
		want = *e.ExitCode
	}
	if hr.ExitCode != want {
		fail("exit code: want %d, got %d (%s)", want, hr.ExitCode, head(string(hr.Stderr), 160))
	}
	if e.StdoutEmpty != nil && (len(hr.Stdout) == 0) != *e.StdoutEmpty {
		fail("stdout empty: want %t, got %d bytes: %q", *e.StdoutEmpty, len(hr.Stdout), head(string(hr.Stdout), 120))
	}
	if e.StdoutMaxBytes != nil && len(hr.Stdout) > *e.StdoutMaxBytes {
		fail("stdout is %d bytes, want at most %d", len(hr.Stdout), *e.StdoutMaxBytes)
	}
	if len(e.StdoutJSON) > 0 {
		var doc any
		if err := json.Unmarshal(hr.Stdout, &doc); err != nil {
			fail("stdout is not JSON: %v", err)
		} else {
			for _, jc := range e.StdoutJSON {
				v, ok := jsonPath(doc, jc.Path)
				if !ok {
					fail("stdout has no %s", jc.Path)
					continue
				}
				s, isStr := v.(string)
				if !isStr {
					b, _ := json.Marshal(v)
					s = string(b)
				}
				if jc.Equals != "" && s != jc.Equals {
					fail("%s = %q, want %q", jc.Path, head(s, 80), jc.Equals)
				}
				if jc.Contains != "" && !strings.Contains(s, jc.Contains) {
					fail("%s does not contain %q (head %q)", jc.Path, jc.Contains, head(s, 100))
				}
				if jc.MaxBytes != nil && len(s) > *jc.MaxBytes {
					fail("%s is %d bytes, want at most %d", jc.Path, len(s), *jc.MaxBytes)
				}
			}
		}
	}
	for _, name := range e.Checks {
		fn, arg := lookupCheck(opt.Registry, name)
		if fn == nil {
			fail("check %q is not registered", name)
			continue
		}
		for _, f := range fn(ctx, &CheckCtx{Arg: arg, Env: env, Adapter: ad}) {
			fail("%s: %s", name, f)
		}
	}
	for _, g := range trip.Changed() {
		fail("tripwire: the real config %s changed during the run", g)
	}
	res.Pass = len(res.Failures) == 0
	return res
}
