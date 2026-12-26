// Package secretref resolves ${where:NAME} references (ADR
// 2026-12-26-query-server). A config file holds only the reference; the value
// lives in this process and never appears in an error or in output.
//
// A new source is one entry in the sources table.
package secretref

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/sources"
)

// Ref is one parsed reference. It is safe to print.
type Ref struct{ Source, Name string }

func (r Ref) String() string { return "${" + r.Source + ":" + r.Name + "}" }

type source struct {
	valid *regexp.Regexp // what a name may look like
	value func(Ref) (string, error)
}

const maxFile = 64 << 10

var table map[string]source

func init() { // not a literal: the functions refer back to the table's errors
	table = map[string]source{
		"env":  {regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`), fromEnv},
		"file": {regexp.MustCompile(`^[^\x00-\x1f]+$`), fromFile},
		"sec":  {regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]*$`), fromSec},
	}
}

// Parse reads one reference. The text is never echoed on failure: someone may
// have pasted the secret itself.
func Parse(s string) (Ref, error) {
	body, ok := strings.CutPrefix(s, "${")
	if ok {
		body, ok = strings.CutSuffix(body, "}")
	}
	where, name, colon := strings.Cut(body, ":")
	if !ok || !colon {
		return Ref{}, fmt.Errorf("expected a reference such as ${env:NAME}, never the value itself (known: %s)", known())
	}
	src, found := table[where]
	if !found {
		return Ref{}, fmt.Errorf("unknown secret source (known: %s)", known())
	}
	if !src.valid.MatchString(name) {
		return Ref{}, fmt.Errorf("the name in a ${%s:...} reference is not valid", where)
	}
	return Ref{where, name}, nil
}

func known() string {
	var k []string
	for n := range table {
		k = append(k, n)
	}
	sort.Strings(k)
	return strings.Join(k, ", ")
}

// Value returns the secret. An empty one is an error.
func (r Ref) Value() (string, error) {
	src, ok := table[r.Source]
	if !ok {
		return "", fmt.Errorf("%s: unknown secret source", r)
	}
	v, err := src.value(r)
	if err != nil {
		return "", fmt.Errorf("%s: %w", r, err)
	}
	if v == "" {
		return "", fmt.Errorf("%s: is empty", r)
	}
	return v, nil
}

// fromEnv: the process, then ~/.config/ctx-optimize/.env. Never a repo's .env.
func fromEnv(r Ref) (string, error) {
	if v := os.Getenv(r.Name); v != "" {
		return v, nil
	}
	if p := sources.GlobalEnvPath(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			if v := sources.ParseDotenv(string(data))[r.Name]; v != "" {
				return v, nil
			}
		}
	}
	return "", errors.New("not set (looked in the environment and ~/.config/ctx-optimize/.env)")
}

func fromFile(r Ref) (string, error) {
	f, err := os.Open(r.Name)
	if err != nil {
		return "", errors.New("cannot open the file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return "", errors.New("cannot read the file")
	}
	if len(data) > maxFile {
		return "", errors.New("the file is too large to be a secret")
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

// sec never prints a value; it hands one to a command. So the program runs
// itself again under `sec run`, and there the value is in the environment.
// EnvPrefix starts the names of the variables sec fills.
const EnvPrefix = "CTX_OPTIMIZE_SECREF_"

func (r Ref) secVar() string {
	return EnvPrefix + fmt.Sprintf("%x", r.Name) // any name becomes a legal variable
}

func fromSec(r Ref) (string, error) {
	if v := os.Getenv(r.secVar()); v != "" {
		return v, nil
	}
	return "", errors.New("sec did not supply it")
}

// SecCommand returns the command that runs argv with every sec reference in
// refs supplied, or nil when none is missing (including: we already are that
// command, so this can never loop).
func SecCommand(refs []Ref, argv []string) (*exec.Cmd, error) {
	var names []string
	for _, r := range refs {
		if r.Source == "sec" && os.Getenv(r.secVar()) == "" {
			names = append(names, r.Name+"="+r.secVar())
		}
	}
	if len(names) == 0 || os.Getenv(EnvPrefix+"ACTIVE") != "" {
		return nil, nil
	}
	bin, err := exec.LookPath("sec")
	if err != nil {
		return nil, errors.New("a ${sec:...} reference needs the sec command, which is not installed")
	}
	cmd := exec.Command(bin, append([]string{"run", strings.Join(names, ","), "--"}, argv...)...)
	cmd.Env = append(os.Environ(), EnvPrefix+"ACTIVE=1")
	return cmd, nil
}

// Forget removes what sec supplied from the environment, so that no program
// started later (git, for one) inherits it. Call it once the values are read.
func Forget() {
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, EnvPrefix) {
			os.Unsetenv(k)
		}
	}
}
