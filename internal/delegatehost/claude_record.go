package delegatehost

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// Claude's undo record is one file per config folder (CLAUDE_CONFIG_DIR), so "off"
// in one folder never consumes the record of another. The default folder keeps the
// file name 0.22.0 used. A 0.22.0 record does not say which folder it was written
// for; it has no config_dir, and a folder may use it only when that folder carries
// our hook or agent files.
const (
	claudeRecordName = "delegate-host-claude.json"
	// claudeOldRecordName keeps a 0.22.0 record that the default folder would
	// otherwise overwrite or delete, while another folder may still need it.
	claudeOldRecordName = "delegate-host-claude-0.22.json"
)

// folder is the cleaned, absolute config folder: the identity of a record.
func (c *ClaudeAdapter) folder() string {
	if abs, err := filepath.Abs(c.ClaudeDir); err == nil {
		return abs
	}
	return filepath.Clean(c.ClaudeDir)
}

func (c *ClaudeAdapter) isDefaultFolder() bool {
	home, err := os.UserHomeDir()
	return err == nil && c.folder() == filepath.Join(home, ".claude")
}

func (c *ClaudeAdapter) ledgerPath() string {
	if c.isDefaultFolder() {
		return filepath.Join(c.StateDir, claudeRecordName)
	}
	sum := sha256.Sum256([]byte(c.folder()))
	return filepath.Join(c.StateDir, "delegate-host-claude-"+hex.EncodeToString(sum[:4])+".json")
}

// record loads the undo record that belongs to this folder. has reports whether
// there is one; old reports that it is an unstamped 0.22.0 record.
func (c *ClaudeAdapter) record() (l StateLedger, has, old bool, err error) {
	l, has, err = loadLedger(c.ledgerPath())
	if err != nil || (has && l.ConfigDir == c.folder()) {
		return l, has, false, err
	}
	if c.carriesOurMarks() {
		for _, name := range []string{claudeRecordName, claudeOldRecordName} {
			prev, ok, err := loadLedger(filepath.Join(c.StateDir, name))
			if err != nil {
				return prev, false, false, err
			}
			if ok && prev.ConfigDir == "" {
				return prev, true, true, nil
			}
		}
	}
	return StateLedger{ManagedEnv: map[string]EnvBackup{}}, false, false, nil
}

// keepOldRecord moves an unstamped record out of the default folder's file name
// before that file is rewritten or removed.
func (c *ClaudeAdapter) keepOldRecord() error {
	if !c.isDefaultFolder() {
		return nil
	}
	l, has, err := loadLedger(c.ledgerPath())
	if err != nil || !has || l.ConfigDir != "" {
		return err
	}
	return os.Rename(c.ledgerPath(), filepath.Join(c.StateDir, claudeOldRecordName))
}

// carriesOurMarks: helpers were switched on in this folder (our routing hook or
// one of our agent files is there).
func (c *ClaudeAdapter) carriesOurMarks() bool {
	if settings, ok, err := readSettingsMap(c.settingsPath()); err == nil && ok &&
		hasHook(settings, ClaudeHookEvent, ClaudeRoutingHookCmd) {
		return true
	}
	entries, _ := os.ReadDir(c.agentsDir())
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") && isManagedFile(filepath.Join(c.agentsDir(), e.Name())) {
			return true
		}
	}
	return false
}

// onlyOurValues narrows a 0.22.0 record to the env keys that still hold what
// ctx-optimize sets: the record may come from another folder, so a value that
// differs is the user's and stays.
func (c *ClaudeAdapter) onlyOurValues(env map[string]any, l *StateLedger) {
	cfg := c.DefaultConfig()
	for _, dir := range []string{c.StateDir, os.Getenv("CTX_OPTIMIZE_STORE")} {
		if saved, ok, err := LoadSavedHostConfig(dir, "claude"); dir != "" && err == nil && ok {
			cfg = saved
		}
	}
	ours := map[string]string{
		"CLAUDE_CODE_SUBAGENT_MODEL":       cfg.SubagentModel,
		"CLAUDE_CODE_SUBAGENT_EFFORT":      cfg.SubagentEffort,
		"CLAUDE_CODE_SUBAGENT_MODEL_FORCE": "1",
	}
	for k, v := range cfg.ProviderEnv {
		ours[k] = v
	}
	for k := range l.ManagedEnv {
		if cur, _ := env[k].(string); cur != ours[k] {
			delete(l.ManagedEnv, k)
		}
	}
}

// HasRecord reports whether an undo record says ctx-optimize switched helpers on
// for this host: "off" must still work after the host's program is gone.
func HasRecord(a HostAdapter) bool {
	var path string
	switch h := a.(type) {
	case *ClaudeAdapter:
		_, has, _, err := h.record()
		return err == nil && has
	case *DevinAdapter:
		path = h.ledgerPath()
	case *OpenCodeAdapter:
		path = h.ledgerPath()
	case *CopilotAdapter:
		path = h.ledgerPath()
	case *AgyAdapter:
		path = h.ledgerPath()
	default:
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}
