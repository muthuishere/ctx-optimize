// Package model is the OPTIONAL model foundation (ADR 41, issue #25): one
// global machine-level YAML config with two independently optional sections,
// `decision` (ToolNexus classifier, System One wire) and `completion`
// (ToolNexus client, OpenAI/Anthropic style). Nothing here runs unless the
// user invokes a `model` verb; with no config file every function reports
// "not configured" and dials nothing. No default endpoint, no provider
// fallback, no repo-level config.
//
// This file (config, credential resolution, status) is stdlib + yaml only. The
// ToolNexus calls live in toolnexus.go, which only the companion binary links.
package model

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// FileName is the global config, beside the store's config.json.
const FileName = "config.yaml"

// Config is the whole file. A nil section means "not configured".
type Config struct {
	Decision   *Section `yaml:"decision,omitempty"`
	Completion *Section `yaml:"completion,omitempty"`
	// Worker configures `delegate run` (ADR 43, issue #31): a bounded agent loop
	// on the model the USER picked. Never run automatically.
	Worker *Worker `yaml:"worker,omitempty"`
}

// Section configures one API. Field names follow the ToolNexus registry
// contract (base_url, style, api_key_env, model); api_key_exec and the limits
// are ctx-optimize additions.
type Section struct {
	BaseURL string `yaml:"base_url"`
	// Style is completion only: openai | anthropic. Decision always speaks
	// the System One wire.
	Style string `yaml:"style,omitempty"`
	Model string `yaml:"model"`
	// APIKeyEnv is the NAME of an env var (process env, then the
	// machine-global ~/.config/ctx-optimize/.env). Never a value.
	APIKeyEnv string `yaml:"api_key_env,omitempty"`
	// APIKeyExec runs a trusted executable that prints the secret named Name.
	APIKeyExec     *ExecRef `yaml:"api_key_exec,omitempty"`
	TimeoutSeconds int      `yaml:"timeout_seconds,omitempty"`
	Retries        *int     `yaml:"retries,omitempty"`
	// MaxTokens is completion only (request cap on the answer).
	MaxTokens int `yaml:"max_tokens,omitempty"`
}

// ExecRef: argv = [Command] + Args + [Name]. Executed directly (no shell);
// the secret is stdout, trimmed. stderr is discarded, never relayed.
type ExecRef struct {
	Command string   `yaml:"command"`
	Args    []string `yaml:"args,omitempty"`
	Name    string   `yaml:"name"`
}

// Path returns the global config path under storeRoot.
func Path(storeRoot string) string { return filepath.Join(storeRoot, FileName) }

// Load reads <storeRoot>/config.yaml. A missing file is NOT an error: it
// returns an empty Config (nothing configured). A malformed or invalid file
// is an error that names the file and never echoes values.
func Load(storeRoot string) (*Config, error) {
	p := Path(storeRoot)
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("model config %s: %w", p, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("model config %s: %w", p, err)
	}
	return cfg, nil
}

// Parse decodes and validates YAML. Unknown keys are rejected (a typo in a
// credential key must not silently disable auth).
func Parse(data []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid YAML: %s", safeYAMLError(err))
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// safeYAMLError describes a parse failure by LINE and kind only. yaml.v3's own
// text quotes the offending VALUE ("cannot unmarshal !!str `sk-...` into int"),
// and a value in a config that holds credential references may be a secret that
// was pasted into the wrong field, so it is never echoed.
func safeYAMLError(err error) string {
	var te *yaml.TypeError
	if errors.As(err, &te) {
		var parts []string
		for _, m := range te.Errors {
			line := yamlLine.FindString(m)
			switch {
			case strings.Contains(m, "not found in type"): // an unknown key: the key name is safe and useful
				if k := unknownKey.FindStringSubmatch(m); k != nil {
					parts = append(parts, strings.TrimSpace(line+" unknown key "+k[1]))
					continue
				}
				parts = append(parts, strings.TrimSpace(line+" unknown key"))
			default:
				parts = append(parts, strings.TrimSpace(line+" a value has the wrong type for its field"))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
	}
	// Syntax errors ("yaml: line 3: did not find expected key") carry no values;
	// still cut at the first line and any quoted text.
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if i := strings.IndexAny(msg, "`'\""); i >= 0 {
		msg = msg[:i] + "(value omitted)"
	}
	return msg
}

var (
	yamlLine   = regexp.MustCompile(`line \d+:`)
	unknownKey = regexp.MustCompile(`field (\S+) not found`)
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Validate checks each present section; absent sections are fine.
func (c *Config) Validate() error {
	if c.Decision != nil {
		if err := c.Decision.validate("decision"); err != nil {
			return err
		}
		if c.Decision.Style != "" {
			return errors.New("decision: style is not configurable (System One wire)")
		}
		if c.Decision.MaxTokens != 0 {
			return errors.New("decision: max_tokens applies to completion only")
		}
	}
	if c.Completion != nil {
		if err := c.Completion.validate("completion"); err != nil {
			return err
		}
		if c.Completion.Style != "openai" && c.Completion.Style != "anthropic" {
			return errors.New("completion: style must be openai or anthropic")
		}
	}
	if c.Worker != nil {
		if err := c.Worker.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Section) validate(name string) error {
	u, err := url.Parse(s.BaseURL)
	if s.BaseURL == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s: base_url must be an http(s) URL (there is no default endpoint)", name)
	}
	if u.User != nil {
		return fmt.Errorf("%s: base_url must not embed credentials", name)
	}
	if s.Model == "" {
		return fmt.Errorf("%s: model is required (there is no default model)", name)
	}
	if s.APIKeyEnv != "" && s.APIKeyExec != nil {
		return fmt.Errorf("%s: set api_key_env or api_key_exec, not both", name)
	}
	if s.APIKeyEnv != "" && !envName.MatchString(s.APIKeyEnv) {
		return fmt.Errorf("%s: api_key_env must be an env-var NAME, never a value", name)
	}
	if x := s.APIKeyExec; x != nil {
		if strings.TrimSpace(x.Command) == "" || x.Name == "" {
			return fmt.Errorf("%s: api_key_exec needs command and name", name)
		}
	}
	if s.TimeoutSeconds < 0 || s.MaxTokens < 0 || (s.Retries != nil && *s.Retries < 0) {
		return fmt.Errorf("%s: timeout_seconds, retries and max_tokens must not be negative", name)
	}
	// A non-local endpoint must name its credential: this keeps the library's
	// implicit provider env vars (OPENAI_API_KEY ...) from ever being picked.
	if !s.local() && s.APIKeyEnv == "" && s.APIKeyExec == nil {
		return fmt.Errorf("%s: a non-local endpoint needs api_key_env or api_key_exec", name)
	}
	return nil
}

// local reports a loopback endpoint, the only kind allowed without a credential.
func (s *Section) local() bool {
	u, err := url.Parse(s.BaseURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}
