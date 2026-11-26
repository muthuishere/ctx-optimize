package model

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/sources"
)

const (
	execTimeout   = 10 * time.Second
	maxSecretSize = 64 << 10
)

// ResolveSecret returns the credential for s ("" with nil error when none is
// configured, which Validate only allows for loopback endpoints). Errors name
// the env var / command but never contain a secret value.
//
// env ladder: process env, then the machine-global dotenv. The repo `.env` is
// deliberately NOT consulted (no repo-level model configuration).
func ResolveSecret(ctx context.Context, s *Section) (string, error) {
	switch {
	case s.APIKeyEnv != "":
		if v, ok := os.LookupEnv(s.APIKeyEnv); ok && v != "" {
			return v, nil
		}
		if p := sources.GlobalEnvPath(); p != "" {
			if data, err := os.ReadFile(p); err == nil {
				if v := sources.ParseDotenv(string(data))[s.APIKeyEnv]; v != "" {
					return v, nil
				}
			}
		}
		return "", fmt.Errorf("credential env var %s is not set (process env or ~/.config/ctx-optimize/.env)", s.APIKeyEnv)
	case s.APIKeyExec != nil:
		return runExec(ctx, s.APIKeyExec)
	}
	return "", nil
}

// runExec executes argv directly (no shell). stderr is discarded and never
// quoted: a misbehaving helper must not be able to route a secret into an
// error message.
func runExec(ctx context.Context, x *ExecRef) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, execTimeout)
	defer cancel()
	argv := append(append([]string{}, x.Args...), x.Name)
	cmd := exec.CommandContext(ctx, x.Command, argv...)
	var out bytes.Buffer
	cmd.Stdout = &limitWriter{w: &out, n: maxSecretSize}
	cmd.Stderr = nil // -> /dev/null
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return "", fmt.Errorf("credential command %q timed out after %s", x.Command, execTimeout)
		case errors.As(err, &ee):
			return "", fmt.Errorf("credential command %q for %s exited with status %d", x.Command, x.Name, ee.ExitCode())
		default:
			return "", fmt.Errorf("credential command %q could not run: %s", x.Command, errKind(err))
		}
	}
	v := strings.TrimRight(out.String(), "\r\n")
	if v == "" {
		return "", fmt.Errorf("credential command %q printed no secret for %s", x.Command, x.Name)
	}
	return v, nil
}

func errKind(err error) string {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return "executable not found"
	}
	if errors.Is(err, os.ErrPermission) {
		return "permission denied"
	}
	return "start failed"
}

type limitWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if len(p) > l.n {
		return 0, errors.New("secret output too large")
	}
	l.n -= len(p)
	return l.w.Write(p)
}
