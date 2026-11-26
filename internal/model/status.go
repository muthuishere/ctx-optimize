package model

import (
	"fmt"
	"io"
	"os"
)

// Status writes which sections are configured. It never resolves, runs or
// prints a credential: only the env-var NAME or the helper command appears.
func Status(w io.Writer, storeRoot string, cfg *Config) {
	p := Path(storeRoot)
	if _, err := os.Stat(p); err != nil {
		fmt.Fprintf(w, "config: none (%s) — no model is configured; nothing calls a model\n", p)
	} else {
		fmt.Fprintf(w, "config: %s\n", p)
	}
	section(w, "decision", cfg.Decision)
	section(w, "completion", cfg.Completion)
	if cfg.Worker == nil {
		fmt.Fprintf(w, "worker: not configured\n")
	} else {
		section(w, "worker", &cfg.Worker.Section)
		fmt.Fprintf(w, "worker limits: turns=%d run_tokens=%d seconds=%d shell=%v retention_days=%d\n",
			cfg.Worker.Turns(), cfg.Worker.RunTokens(), cfg.Worker.Seconds(), cfg.Worker.AllowShell, cfg.Worker.Retention())
	}
}

func section(w io.Writer, name string, s *Section) {
	if s == nil {
		fmt.Fprintf(w, "%s: not configured\n", name)
		return
	}
	cred := "none (loopback endpoint)"
	switch {
	case s.APIKeyEnv != "":
		cred = "env " + s.APIKeyEnv
	case s.APIKeyExec != nil:
		cred = fmt.Sprintf("exec %s (secret name %s)", s.APIKeyExec.Command, s.APIKeyExec.Name)
	}
	fmt.Fprintf(w, "%s: configured  endpoint=%s model=%s credential=%s\n", name, s.BaseURL, s.Model, cred)
}
