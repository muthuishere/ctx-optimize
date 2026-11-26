// Package call holds the ToolNexus-linked model calls. Only the companion
// binary imports it (ADR 39): the main binary must not link ToolNexus.
package call

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"

	"github.com/muthuishere/ctx-optimize/internal/model"
	"github.com/muthuishere/ctx-optimize/internal/sources"
)

// This file is the ONLY place ToolNexus is imported. It adds no model client:
// Decide is tn.CreateClassifier + tn.Ask, Complete is tn.CreateClient +
// Client.Run with a nil toolkit (no tools). Compiled into the companion
// binary only (ADR 39).

// privateKeyEnv is the process-private variable the resolved decision
// credential is handed to the classifier through (it accepts an env-var NAME,
// never a value). Set for the duration of one call, then removed.
const privateKeyEnv = "CTX_OPTIMIZE_MODEL_DECISION_KEY"

// Question is one typed decision question. Without Options it is a yes/no
// (noul) question; with Options it is a pick-one (choice) question.
type Question struct {
	Name         string            `json:"name"`
	Instructions string            `json:"instructions"`
	Options      map[string]string `json:"options,omitempty"` // id -> meaning
}

// Answer is one banded answer.
type Answer struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`            // noul probability / choice confidence
	Band   string  `json:"band"`             // yes | no | uncertain
	Choice string  `json:"choice,omitempty"` // picked option id (choice only)
}

// Decide asks the configured decision model the questions about state.
func Decide(ctx context.Context, s *model.Section, state any, qs []Question) ([]Answer, error) {
	if s == nil {
		return nil, errors.New("decision is not configured (see config.example.yaml)")
	}
	secret, err := model.ResolveSecret(ctx, s)
	if err != nil {
		return nil, err
	}
	opts := tn.ClassifierOptions{
		Style:      tn.StyleSystemOne,
		BaseURL:    s.BaseURL,
		Model:      s.Model,
		Timeout:    timeout(s),
		HTTPClient: noRedirectClient(),
	}
	opts.Retries = retries(s)
	if secret != "" {
		if err := os.Setenv(privateKeyEnv, secret); err != nil {
			return nil, errors.New("cannot stage credential")
		}
		defer os.Unsetenv(privateKeyEnv)
		opts.APIKeyEnv = privateKeyEnv
	}
	c, err := tn.CreateClassifier(opts)
	if err != nil {
		return nil, scrubErr(err, secret)
	}
	jq := make([]tn.JudgeQuestion, 0, len(qs))
	for _, q := range qs {
		if len(q.Options) > 0 {
			jq = append(jq, tn.Choice(q.Name, q.Instructions, q.Options))
		} else {
			jq = append(jq, tn.Noul(q.Name, q.Instructions))
		}
	}
	answers, err := tn.Ask(ctx, c, state, jq)
	if err != nil {
		return nil, scrubErr(err, secret)
	}
	out := make([]Answer, 0, len(qs))
	for _, q := range qs {
		a := answers[q.Name]
		out = append(out, Answer{Name: q.Name, Value: a.Value(), Band: a.Band, Choice: a.Choice()})
	}
	return out, nil
}

// CompletionResult is a finished completion.
type CompletionResult struct {
	Text  string `json:"text"`
	Model string `json:"model"`
}

// Complete sends one prompt to the configured completion model. No tools, no
// fallback models, no conversation store.
func Complete(ctx context.Context, s *model.Section, prompt string) (CompletionResult, error) {
	if s == nil {
		return CompletionResult{}, errors.New("completion is not configured (see config.example.yaml)")
	}
	secret, err := model.ResolveSecret(ctx, s)
	if err != nil {
		return CompletionResult{}, err
	}
	if secret == "" {
		// ToolNexus refuses a keyless client on any host. Only a loopback
		// endpoint reaches here (config validation), so send an inert
		// placeholder, the convention local servers (llama.cpp, vLLM) accept.
		secret = "not-needed"
	}
	opts := tn.ClientOptions{
		BaseURL:    s.BaseURL,
		Style:      tn.ClientStyle(s.Style),
		Model:      s.Model,
		APIKey:     secret,
		TimeoutMs:  int(timeout(s) / time.Millisecond),
		MaxTurns:   1,
		HTTPClient: noRedirectClient(),
	}
	opts.Retries = retries(s)
	if s.MaxTokens > 0 {
		opts.RequestParams = map[string]any{"max_tokens": s.MaxTokens}
	}
	res, err := tn.CreateClient(opts).Run(ctx, prompt, nil)
	if err != nil {
		return CompletionResult{}, scrubErr(err, secret)
	}
	return CompletionResult{Text: res.Text, Model: res.Model}, nil
}

func timeout(s *model.Section) time.Duration {
	if s.TimeoutSeconds > 0 {
		return time.Duration(s.TimeoutSeconds) * time.Second
	}
	return 30 * time.Second
}

// noRedirectClient never follows a redirect: an Authorization header must not
// be replayed to a host the config did not name.
func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// scrubErr passes a library error through the repo's value-scrub choke.
func scrubErr(err error, secret string) error {
	return fmt.Errorf("%s", sources.Scrub([]string{secret}, err.Error()))
}

// retries maps the config to the library's convention (0 means "default 2",
// -1 means "none"). Unset means none: a failed call is never silently re-billed.
func retries(s *model.Section) int {
	if s.Retries == nil || *s.Retries == 0 {
		return -1
	}
	return *s.Retries
}
