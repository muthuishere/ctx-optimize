package skills

import (
	"os"
	"path/filepath"
)

// Client detection for the automatic install (ADR 42, amending ADR
// 2026-08-15 D1). Verified 2026-11-26 with a throwaway $HOME and
// `devin skills list`: Devin reads BOTH ~/.claude/skills and ~/.agents/skills
// and lists a skill present in both twice. So the rule is one copy per client:
//
//   - ~/.claude/skills  — Claude Code, Devin, Copilot (all read it);
//   - ~/.agents/skills  — only for a client that reads .agents and NOT .claude
//     (Codex), never "just for Devin".
//
// Detection is PATH-based (plus ~/.claude for Claude Code, which is often
// launched from an IDE). A client with no binary on PATH is not detected;
// `ctx-optimize install --claude|--codex` is the repair.

// readsClaudeSkills lists the clients served by ~/.claude/skills.
var readsClaudeSkills = map[string]bool{"claude": true, "devin": true, "copilot": true, "opencode": true}

// SkillDirFor is the single skill directory that serves one client.
func SkillDirFor(plat string) (string, error) {
	if plat == "claude" {
		return ClaudeOwnSkillDir()
	}
	if readsClaudeSkills[plat] {
		return ClaudeSkillDir()
	}
	return AgentsSkillDir()
}

// DetectedPlatforms reports the clients present on this machine.
func DetectedPlatforms() []string {
	var out []string
	for _, p := range []string{"claude", "devin", "copilot", "codex"} {
		if detected(p) {
			out = append(out, p)
		}
	}
	return out
}

func detected(p string) bool {
	if OnPath(p) {
		return true
	}
	if p == "claude" {
		if home, err := os.UserHomeDir(); err == nil {
			if st, err := os.Stat(filepath.Dir(ClaudeSettingsPath(home))); err == nil && st.IsDir() {
				return true
			}
		}
	}
	return false
}

// AutoSkillTargets are the skill dirs the first-run install writes: one per
// detected client, deduplicated. Nothing detected means nothing written.
func AutoSkillTargets() ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, p := range DetectedPlatforms() {
		d, err := SkillDirFor(p)
		if err != nil {
			return nil, err
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, nil
}

// ReadsClaudeSettings reports whether a detected client reads hooks from
// ~/.claude/settings.json (Claude Code natively, Devin by verified
// compatibility, #26).
func ReadsClaudeSettings() bool { return detected("claude") || detected("devin") }
