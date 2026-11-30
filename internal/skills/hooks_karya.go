package skills

import (
	"os"
	"path/filepath"
)

// Karya (an agent runtime with its own CLI) has Claude-shaped command hooks in its
// own file, ~/.karya/karya.json, under the same "hooks" key (ADR
// 2026-11-30-karya-host). It reads ONLY that file for user-level hooks (never
// ~/.claude/settings.json), so there is no double-run to guard against; the
// entry still carries --host karya because the payload shape differs from
// Claude's and Devin's.
const (
	KaryaHostFlag        = " --host karya"
	KaryaPostToolCommand = PostToolCommand + KaryaHostFlag
	KaryaPreToolCommand  = PreToolCommand + KaryaHostFlag
)

// KaryaConfigPath is Karya's user-level settings file. Karya resolves its home
// as os.UserHomeDir() and has no relocation variable of its own, so HOME is
// the one that moves it (the e2e and every test pin HOME).
func KaryaConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".karya", "karya.json"), nil
}

// KaryaFound reports whether Karya is on this machine: the binary on PATH or
// its config directory present.
func KaryaFound() bool {
	if OnPath("karya") {
		return true
	}
	p, err := KaryaConfigPath()
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Dir(p))
	return err == nil && st.IsDir()
}

// InstallKaryaPreToolImage registers the image hook on Karya's "read" tool
// (the name verified on karya dev dfef7ad+). Karya's own read shrinks an image
// to 1568 px; PreToolUse updatedInput can still point the read at our smaller
// copy (measured: a 1920x1080 image reaches the model at 1429 px natively and
// at 1024 px with our copy). The binary passes anything that is not an image
// read through.
func InstallKaryaPreToolImage() (string, bool, error) {
	p, err := KaryaConfigPath()
	if err != nil {
		return "", false, err
	}
	return installEventHookExact(p, "PreToolUse", "read", PreToolCommand, KaryaPreToolCommand, 15)
}

// InstallKaryaPostTool registers the catch-all compression hook (matcher "*")
// in karya.json, merging into any hooks the user already has.
func InstallKaryaPostTool() (string, bool, error) {
	p, err := KaryaConfigPath()
	if err != nil {
		return "", false, err
	}
	return installCatchAllPostTool(p, KaryaPostToolCommand)
}
