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
