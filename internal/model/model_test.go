package model

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const goodYAML = `
decision:
  base_url: http://127.0.0.1:9/v1
  model: m-dec
completion:
  base_url: https://llm.example.test/v1
  style: openai
  model: m-comp
  api_key_env: SOME_KEY_NAME
  timeout_seconds: 5
  retries: 1
  max_tokens: 64
`

func TestAbsentConfigMeansNothingConfigured(t *testing.T) {
	root := t.TempDir()
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Decision != nil || cfg.Completion != nil {
		t.Fatalf("absent config must configure nothing: %+v", cfg)
	}
	var out bytes.Buffer
	Status(&out, root, cfg)
	for _, want := range []string{"nothing calls a model", "decision: not configured", "completion: not configured"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status missing %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(Path(root)); err == nil {
		t.Error("Load must never create the config file")
	}
}

func TestSectionsAreIndependentlyOptional(t *testing.T) {
	cfg, err := Parse([]byte("decision:\n  base_url: http://localhost:1\n  model: m\n"))
	if err != nil || cfg.Decision == nil || cfg.Completion != nil {
		t.Fatalf("decision-only: %v %+v", err, cfg)
	}
	cfg, err = Parse([]byte("completion:\n  base_url: http://localhost:1\n  style: anthropic\n  model: m\n"))
	if err != nil || cfg.Decision != nil || cfg.Completion == nil {
		t.Fatalf("completion-only: %v %+v", err, cfg)
	}
	if _, err := Parse([]byte("")); err != nil {
		t.Fatalf("empty file is valid: %v", err)
	}
}

func TestMalformedAndInvalidConfigFailClearly(t *testing.T) {
	cases := map[string]string{
		"not yaml":            "decision: [unclosed",
		"unknown key":         "decision:\n  base_url: http://localhost:1\n  model: m\n  api_key: sk-literal\n",
		"no endpoint":         "decision:\n  model: m\n",
		"no model":            "decision:\n  base_url: http://localhost:1\n",
		"remote without cred": "decision:\n  base_url: https://x.example.test\n  model: m\n",
		"value as env name":   "decision:\n  base_url: https://x.example.test\n  model: m\n  api_key_env: sk-abc-123\n",
		"both credentials":    "decision:\n  base_url: http://localhost:1\n  model: m\n  api_key_env: A\n  api_key_exec: {command: x, name: A}\n",
		"exec without name":   "decision:\n  base_url: http://localhost:1\n  model: m\n  api_key_exec: {command: x}\n",
		"completion no style": "completion:\n  base_url: http://localhost:1\n  model: m\n",
		"decision style":      "decision:\n  base_url: http://localhost:1\n  model: m\n  style: openai\n",
		"url credentials":     "decision:\n  base_url: http://user:pw-in-url@localhost:1\n  model: m\n",
		"negative timeout":    "decision:\n  base_url: http://localhost:1\n  model: m\n  timeout_seconds: -1\n",
	}
	for name, y := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(y))
			if err == nil {
				t.Fatal("want an error")
			}
			if strings.Contains(err.Error(), "sk-literal") || strings.Contains(err.Error(), "sk-abc-123") || strings.Contains(err.Error(), "pw-in-url") {
				t.Errorf("error echoes a value: %v", err)
			}
		})
	}
	root := t.TempDir()
	if err := os.WriteFile(Path(root), []byte("decision: [unclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), FileName) {
		t.Fatalf("Load error must name the file: %v", err)
	}
}

func TestStatusShowsNamesNeverValues(t *testing.T) {
	t.Setenv("SOME_KEY_NAME", "sk-VALUE-MUST-NOT-PRINT")
	cfg, err := Parse([]byte(goodYAML))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	Status(&out, t.TempDir(), cfg)
	s := out.String()
	if strings.Contains(s, "sk-VALUE-MUST-NOT-PRINT") {
		t.Fatalf("status leaked a value:\n%s", s)
	}
	for _, want := range []string{"decision: configured", "completion: configured", "env SOME_KEY_NAME", "credential=none (loopback endpoint)"} {
		if !strings.Contains(s, want) {
			t.Errorf("status missing %q:\n%s", want, s)
		}
	}
}

func TestResolveSecretFromEnvNameAndGlobalDotenv(t *testing.T) {
	ctx := context.Background()
	s := &Section{APIKeyEnv: "CTXOPT_TEST_KEY"}
	if _, err := ResolveSecret(ctx, s); err == nil || !strings.Contains(err.Error(), "CTXOPT_TEST_KEY") {
		t.Fatalf("unset env must name the variable: %v", err)
	}
	dot := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(dot, []byte("CTXOPT_TEST_KEY=from-global-dotenv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTX_OPTIMIZE_GLOBAL_ENV", dot)
	if v, err := ResolveSecret(ctx, s); err != nil || v != "from-global-dotenv" {
		t.Fatalf("global dotenv rung: %q %v", v, err)
	}
	t.Setenv("CTXOPT_TEST_KEY", "from-process-env")
	if v, _ := ResolveSecret(ctx, s); v != "from-process-env" {
		t.Fatalf("process env must win: %q", v)
	}
	if v, err := ResolveSecret(ctx, &Section{}); v != "" || err != nil {
		t.Fatalf("no credential configured: %q %v", v, err)
	}
}

// The repo-root .env is NOT part of this ladder (no repo-level model config).
func TestResolveSecretIgnoresRepoDotenv(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("CTXOPT_REPO_KEY=repo-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTX_OPTIMIZE_GLOBAL_ENV", filepath.Join(t.TempDir(), "none"))
	t.Chdir(repo)
	if v, err := ResolveSecret(context.Background(), &Section{APIKeyEnv: "CTXOPT_REPO_KEY"}); err == nil || v != "" {
		t.Fatalf("repo .env must not be read: %q %v", v, err)
	}
}

// The shipped sample must stay a valid config.
func TestExampleConfigParses(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(b)
	if err != nil {
		t.Fatalf("config.example.yaml: %v", err)
	}
	if cfg.Decision == nil || cfg.Completion == nil || cfg.Decision.APIKeyExec == nil || cfg.Completion.APIKeyEnv == "" {
		t.Fatalf("sample should show both sections and both credential forms: %+v", cfg)
	}
}

func helper(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("posix helper script")
	}
	p := filepath.Join(t.TempDir(), "helper.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExecSecretUsesArgvNotShell(t *testing.T) {
	dir := t.TempDir()
	h := helper(t, `printf 'tok:%s:%s\n' "$1" "$2"`)
	// A hostile name must arrive as ONE literal argv element: nothing
	// evaluates it.
	name := "NAME;touch " + filepath.Join(dir, "PWNED") + " $(id)"
	got, err := ResolveSecret(context.Background(), &Section{APIKeyExec: &ExecRef{Command: h, Args: []string{"get"}, Name: name}})
	if err != nil {
		t.Fatal(err)
	}
	if got != "tok:get:"+name {
		t.Fatalf("argv = [get, name], stdout trimmed; got %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
		t.Fatal("name was evaluated by a shell")
	}
}

func TestExecFailureNeverQuotesHelperOutput(t *testing.T) {
	const secret = "sk-HELPER-SECRET-VALUE"
	// The helper prints the secret on stdout AND stderr, then fails.
	h := helper(t, `echo `+secret+`; echo `+secret+` >&2; exit 3`)
	_, err := ResolveSecret(context.Background(), &Section{APIKeyExec: &ExecRef{Command: h, Name: "K"}})
	if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "status 3") {
		t.Fatalf("want a status error without the secret: %v", err)
	}
	if _, err := ResolveSecret(context.Background(), &Section{APIKeyExec: &ExecRef{Command: filepath.Join(t.TempDir(), "missing"), Name: "K"}}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing executable: %v", err)
	}
	empty := helper(t, `exit 0`)
	if _, err := ResolveSecret(context.Background(), &Section{APIKeyExec: &ExecRef{Command: empty, Name: "K"}}); err == nil {
		t.Fatal("empty output is an error")
	}
}

// A secret pasted into the wrong field must never come back in an error: the
// message names the line and the kind of problem, never the value.
func TestYAMLErrorsNeverEchoValues(t *testing.T) {
	const secret = "sk-PASTED-SECRET-77889900"
	cases := map[string]string{
		"wrong type":        "decision:\n  base_url: http://127.0.0.1:1\n  model: m\n  timeout_seconds: " + secret + "\n",
		"quoted wrong type": "completion:\n  base_url: http://127.0.0.1:1\n  model: m\n  style: openai\n  max_tokens: \"" + secret + "\"\n",
		"syntax":            "decision:\n  base_url: \"" + secret + "\n  model: [\n",
		"unknown key":       "decision:\n  base_url: http://127.0.0.1:1\n  model: m\n  api_key: " + secret + "\n",
		"value as env name": "decision:\n  base_url: http://127.0.0.1:1\n  model: m\n  api_key_env: " + secret + "\n",
		"url credentials":   "decision:\n  base_url: http://user:" + secret + "@127.0.0.1:1\n  model: m\n",
	}
	for name, doc := range cases {
		_, err := Parse([]byte(doc))
		if err == nil {
			t.Errorf("%s: must fail", name)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error echoed the value: %v", name, err)
		}
		if !strings.Contains(err.Error(), "line") && !strings.Contains(err.Error(), "decision") && !strings.Contains(err.Error(), "completion") {
			t.Errorf("%s: the error should still say where: %v", name, err)
		}
	}
	// The unknown key NAME is useful and safe; keep it.
	if _, err := Parse([]byte(cases["unknown key"])); err == nil || !strings.Contains(err.Error(), "api_key") {
		t.Errorf("an unknown key should be named: %v", err)
	}
}

func TestWorkerSectionValidation(t *testing.T) {
	ok := "worker:\n  base_url: http://127.0.0.1:8080/v1\n  style: openai\n  model: m\n"
	c, err := Parse([]byte(ok))
	if err != nil || c.Worker == nil || c.Worker.Turns() != DefaultWorkerTurns || c.Worker.AllowShell {
		t.Fatalf("minimal worker: %+v %v", c, err)
	}
	for name, bad := range map[string]string{
		"no style":        "worker:\n  base_url: http://127.0.0.1:1/v1\n  model: m\n",
		"no model":        "worker:\n  base_url: http://127.0.0.1:1/v1\n  style: openai\n",
		"remote no key":   "worker:\n  base_url: https://api.example.com/v1\n  style: openai\n  model: m\n",
		"shell no list":   ok + "  allow_shell: true\n",
		"list no shell":   ok + "  shell_allow: [\"go test\"]\n",
		"shell syntax":    ok + "  allow_shell: true\n  shell_allow: [\"go test | cat\"]\n",
		"negative budget": ok + "  max_turns: -1\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s: want a validation error", name)
		}
	}
	if _, err := Parse([]byte(ok + "  allow_shell: true\n  shell_allow: [\"go test\", \"go vet\"]\n")); err != nil {
		t.Errorf("valid shell config rejected: %v", err)
	}
}
