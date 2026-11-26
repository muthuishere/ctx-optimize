package model

import (
	"errors"
	"fmt"
	"strings"
)

// Worker is the optional `worker` section (ADR 43, issue #31). It reuses the
// completion Section fields (endpoint, style, model, credential reference,
// timeouts) and adds the bounds of the agent loop. Every default is the safe
// one: no shell, no network tools, a hard turn/token/time budget.
type Worker struct {
	Section `yaml:",inline"`
	// MaxTurns caps the tool-calling loop (default 20).
	MaxTurns int `yaml:"max_turns,omitempty"`
	// MaxRunTokens caps prompt+completion tokens across the WHOLE run
	// (default 200000). Distinct from max_tokens, the per-request answer cap.
	MaxRunTokens int `yaml:"max_run_tokens,omitempty"`
	// RunSeconds is the whole-run deadline (default 1200).
	RunSeconds int `yaml:"run_seconds,omitempty"`
	// AllowShell turns on the bash tool. Default false. Even when true it is a
	// convenience filter (ShellAllow argv prefixes, no metacharacters), NOT a
	// sandbox: `write` plus `go test` runs worker-authored code with the user's
	// privileges.
	AllowShell bool `yaml:"allow_shell,omitempty"`
	// ShellAllow lists allowed command prefixes, e.g. "go test", "npm test".
	ShellAllow []string `yaml:"shell_allow,omitempty"`
	// RetentionDays is how long resume transcripts are kept (default 7).
	RetentionDays int `yaml:"retention_days,omitempty"`
}

// Defaults applied when a value is zero.
const (
	DefaultWorkerTurns     = 20
	DefaultWorkerRunTokens = 200000
	DefaultWorkerSeconds   = 1200
	DefaultWorkerRetention = 7
)

func (w *Worker) validate() error {
	if err := w.Section.validate("worker"); err != nil {
		return err
	}
	if w.Style != "openai" && w.Style != "anthropic" {
		return errors.New("worker: style must be openai or anthropic")
	}
	if w.MaxTurns < 0 || w.MaxRunTokens < 0 || w.RunSeconds < 0 || w.RetentionDays < 0 {
		return errors.New("worker: max_turns, max_run_tokens, run_seconds and retention_days must not be negative")
	}
	if !w.AllowShell && len(w.ShellAllow) > 0 {
		return errors.New("worker: shell_allow is set but allow_shell is false")
	}
	if w.AllowShell && len(w.ShellAllow) == 0 {
		return errors.New("worker: allow_shell needs a non-empty shell_allow list (there is no default command set)")
	}
	for _, p := range w.ShellAllow {
		if strings.TrimSpace(p) == "" || strings.ContainsAny(p, ";&|<>$`\n\\(){}*?~\"'") {
			return fmt.Errorf("worker: shell_allow entry %q must be plain words (no shell syntax)", p)
		}
	}
	return nil
}

// Effective returns the value or its default.
func (w *Worker) Turns() int     { return orInt(w.MaxTurns, DefaultWorkerTurns) }
func (w *Worker) RunTokens() int { return orInt(w.MaxRunTokens, DefaultWorkerRunTokens) }
func (w *Worker) Seconds() int   { return orInt(w.RunSeconds, DefaultWorkerSeconds) }
func (w *Worker) Retention() int { return orInt(w.RetentionDays, DefaultWorkerRetention) }
func orInt(v, d int) int {
	if v > 0 {
		return v
	}
	return d
}
