package app

// First-run install (ADR 2026-08-15-skills-on-by-default, D1).
//
// The adoption gap this closes: `npm install -g @muthuishere/ctx-optimize`
// gives the user a CLI their agent never calls, because `install --skills` is a
// second command nobody runs. The graph gets built, is correct, and is
// invisible.
//
// The mechanism is deliberately NOT an npm postinstall (D0): postinstall is the
// supply-chain shape teams block, `npm ci --ignore-scripts` skips it for exactly
// the users most likely to care, it writes to $HOME before the binary has ever
// run, and it covers only the npm channel. Running the binary is the act of
// consent, and it is the one event every channel shares — npm, go install, the
// tarballs, a bare downloaded binary.
//
// What it may write, and what it may not:
//
//   - the skill (~/.claude/skills/ctx-optimize, ~/.agents/skills/ctx-optimize)
//     and the prompt hooks — yes.
//   - the GLOBAL always-on rule in ~/.claude/CLAUDE.md / ~/.codex/AGENTS.md —
//     NO. That is a larger claim on the user's machine and stays with the
//     explicit `install` verb; first run only says the verb exists (owner
//     decision, 2026-08-15).
//   - anything inside a repo (the CLAUDE.md/AGENTS.md pointer block) — NO.
//     That is a committed, reviewable change to someone else's repository and
//     stays an explicit act, with `init`.
//
// It announces every path it wrote and how to undo it, on ONE line. A tool that
// writes into $HOME silently is not something this project ships, whatever the
// convenience. The announcement goes to STDERR so a first run of
// `query --json` still emits parseable JSON on stdout; the TTY test is on
// stdout, per the ADR, because stdout is what tells us a human is watching.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// noAutoInstallEnv is the user's off switch, and it is checked before anything
// is read or written.
const noAutoInstallEnv = "CTX_OPTIMIZE_NO_AUTO_INSTALL"

// assumeTTYEnv forces the terminal test to pass. Tests need it (they inject a
// bytes.Buffer, which is never a char device), and it is the honest escape for
// a user whose terminal multiplexer or wrapper hides the tty.
const assumeTTYEnv = "CTX_OPTIMIZE_ASSUME_TTY"

// ciEnvVars: ANY of these set to a non-empty value suppresses the install. A
// container running one `query` in a pipeline must not accrete files in its
// home directory, and the conservative direction here is always "do nothing".
var ciEnvVars = []string{
	"CI", "CONTINUOUS_INTEGRATION", "BUILD_NUMBER",
	"GITHUB_ACTIONS", "GITLAB_CI", "CIRCLECI", "BUILDKITE", "DRONE",
	"JENKINS_URL", "TEAMCITY_VERSION", "TF_BUILD", "APPVEYOR",
	"BITBUCKET_BUILD_NUMBER", "CODEBUILD_BUILD_ID", "HUDSON_URL",
}

// noAutoInstallVerbs never trigger it. `install`/`uninstall`/`update` own this
// surface explicitly (auto-installing under `uninstall` would fight the user);
// `hook-context` and `__autosync` are machine lanes; `version`/`help` are
// diagnostics that must stay inert, because they are what a script or a
// build task runs to check the binary exists.
var noAutoInstallVerbs = map[string]bool{
	"install": true, "uninstall": true, "update": true,
	"hook-context": true, "__autosync": true, "__compact": true, "__clean": true, "compress": true, "read-lines": true, "hook": true,
	"version": true, "--version": true, "-v": true,
	"help": true, "--help": true, "-h": true,
}

// firstRunStampPath is the record that makes the second run silent: the
// machine-global config dir the dotenv ladder already uses. It lives OUTSIDE
// the store, so deleting a store does not re-trigger, and outside the skill
// dirs, so `uninstall` (which removes those) is respected rather than undone by
// the next verb.
func firstRunStampPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "ctx-optimize", "auto-install.json"), nil
}

// maybeFirstRunInstall runs after the --help check and before dispatch. It
// never changes the verb's exit code: a failed courtesy install is reported and
// stepped over, not escalated.
// firstRun is maybeFirstRunInstall behind a seam, so a test can see which writer Run hands it.
var firstRun = maybeFirstRunInstall

func maybeFirstRunInstall(cmd string, stdout, stderr io.Writer) {
	if !firstRunEligible(cmd, stdout) {
		maybeTopUp(cmd, stdout, stderr)
		return
	}
	written, err := firstRunInstall()
	if err != nil {
		fmt.Fprintf(stderr, "ctx-optimize: first-run skill install skipped (%v)\n", err)
		return
	}
	if len(written) == 0 {
		return
	}
	fmt.Fprintf(stderr, "ctx-optimize: first run — installed the agent skill, the prompt hook and a SessionStart hook (fixed text, in ~/.claude/settings.json when Claude Code or Devin is present; Devin also gets its post-compaction pointer hooks in ~/.config/devin/config.json), writing %s. Undo with `ctx-optimize uninstall`; skip with %s=1.\n",
		strings.Join(written, ", "), noAutoInstallEnv)
	fmt.Fprintf(stderr, "ctx-optimize: installed an agent CLI later? Run `ctx-optimize install` to add its skill and hooks.\n")
	fmt.Fprintf(stderr, "ctx-optimize: `ctx-optimize install` additionally adds the always-on \"knowledge graph before grep\" rule to your global ~/.claude/CLAUDE.md and ~/.codex/AGENTS.md — first run does not touch those, or any repo.\n")
}

// firstRunEligible answers "would writing to $HOME right now be a surprise?".
// Every branch fails toward NO.
func firstRunEligible(cmd string, stdout io.Writer) bool {
	if os.Getenv(noAutoInstallEnv) != "" {
		return false
	}
	if isCI() {
		return false
	}
	if !isTerminal(stdout) {
		return false
	}
	if noAutoInstallVerbs[cmd] {
		return false
	}
	if _, known := verbFlags[cmd]; !known {
		return false // an alias we do not know, or a typo about to be rejected
	}
	stamp, err := firstRunStampPath()
	if err != nil {
		return false
	}
	if _, err := os.Stat(stamp); err == nil {
		return false // recorded: we have done this once, and once is the deal
	}
	dirs, err := skills.Targets(true)
	if err != nil {
		return false
	}
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, "SKILL.md")); err == nil {
			return false // already installed by hand; leave it alone
		}
	}
	return true
}

// firstRunStamp is the on-disk record. Seen lists every skill dir whose client
// was detected when the stamp was last written: a dir in Seen that has no skill
// was removed on purpose (uninstall), so it is never re-added; a detected dir
// NOT in Seen is a client installed later. Older stamps have no Seen; their
// Paths stand in for it.
type firstRunStamp struct {
	At    string   `json:"at"`
	Paths []string `json:"paths"`
	Seen  []string `json:"seen,omitempty"`
}

// maybeTopUp (ADR 46) adds the skill for a client installed after first run.
// It writes the skill dir only (hooks stay the explicit `install`'s job: they
// edit user config files), same gates as first run, and only for dirs the
// stamp has never seen, so uninstall is still respected. Never fails the verb.
func readStamp() (string, firstRunStamp, bool) {
	var st firstRunStamp
	p, err := firstRunStampPath()
	if err != nil {
		return "", st, false
	}
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &st) != nil {
		return p, st, false
	}
	// A stamp that says nothing (hand-edited, truncated) knows no dirs: acting
	// on it would treat every uninstalled dir as new.
	if st.At == "" && len(st.Paths) == 0 && len(st.Seen) == 0 {
		return p, st, false
	}
	return p, st, true
}

// recordSeenClients is called by the explicit install and uninstall: whatever
// clients are detected at that moment are marked as handled, so a later
// uninstall is never undone by a top-up for a client the stamp has not seen.
func recordSeenClients() {
	p, st, ok := readStamp()
	if !ok {
		return
	}
	targets, err := skills.AutoSkillTargets()
	if err != nil {
		return
	}
	dirty := false
	known := map[string]bool{}
	for _, x := range st.Seen {
		known[x] = true
	}
	for _, x := range st.Paths {
		known[x] = true
	}
	for _, d := range targets {
		if !known[d] {
			st.Seen = appendUnique(st.Seen, d)
			dirty = true
		}
	}
	if !dirty {
		return
	}
	for _, x := range st.Paths {
		st.Seen = appendUnique(st.Seen, x)
	}
	if nb, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = os.WriteFile(p, append(nb, '\n'), 0o644)
	}
}

func maybeTopUp(cmd string, stdout, stderr io.Writer) {
	if os.Getenv(noAutoInstallEnv) != "" || isCI() || !isTerminal(stdout) || noAutoInstallVerbs[cmd] {
		return
	}
	if _, known := verbFlags[cmd]; !known {
		return
	}
	stampPath, st, ok := readStamp()
	if !ok {
		return
	}
	root, err := store.Root("")
	if err != nil {
		return
	}
	c, err := store.LoadGlobalConfig(root)
	if err != nil || c.Skills != "" {
		return // unreadable config, or an explicit skills setting: not ours to widen
	}
	targets, err := skills.AutoSkillTargets()
	if err != nil {
		return
	}
	known := map[string]bool{}
	for _, p := range st.Paths {
		known[p] = true
	}
	for _, p := range st.Seen {
		known[p] = true
	}
	// A Claude folder moved by CLAUDE_CONFIG_DIR: an uninstall that only knew
	// ~/.claude/skills still holds for it.
	ownClaude, _ := skills.ClaudeOwnSkillDir()
	homeClaude, _ := skills.ClaudeSkillDir()
	uninstalled := false
	if _, err := os.Stat(filepath.Join(homeClaude, "SKILL.md")); err != nil && known[homeClaude] {
		uninstalled = true
	}
	var added []string
	dirty := false
	for _, d := range targets {
		if known[d] {
			continue
		}
		if uninstalled && d == ownClaude {
			st.Seen = appendUnique(st.Seen, d)
			dirty = true
			continue
		}
		if _, err := os.Stat(filepath.Join(d, "SKILL.md")); err == nil {
			st.Seen = appendUnique(st.Seen, d) // there by hand: remember it, leave it alone
			dirty = true
			continue
		}
		if skills.InstallDir(d) == nil {
			added = append(added, d)
			st.Seen = appendUnique(st.Seen, d)
			dirty = true
		}
	}
	if dirty {
		for _, p := range st.Paths {
			st.Seen = appendUnique(st.Seen, p)
		}
		if nb, err := json.MarshalIndent(st, "", "  "); err == nil {
			_ = os.WriteFile(stampPath, append(nb, '\n'), 0o644)
		}
	}
	if len(added) > 0 {
		fmt.Fprintf(stderr, "ctx-optimize: new agent client detected — installed the skill into %s. Run `ctx-optimize install` for its hooks. Undo with `ctx-optimize uninstall`; skip with %s=1.\n", strings.Join(added, ", "), noAutoInstallEnv)
	}
}

func appendUnique(list []string, p string) []string {
	for _, x := range list {
		if x == p {
			return list
		}
	}
	return append(list, p)
}

func isCI() bool {
	for _, k := range ciEnvVars {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// isTerminal reports whether w is a real terminal — a human watching. A pipe,
// a regular file, `>/dev/null`, a test buffer and a captured CI log all read as
// false.
//
// It asks the kernel (the terminal ioctl, tty_unix.go), NOT the file mode: the
// first cut tested `os.ModeCharDevice`, and /dev/null is a character device, so
// `ctx-optimize add . >/dev/null 2>&1` — the redirect every cron job and
// Dockerfile RUN line uses — read as a terminal and installed 40 files into
// $HOME. That is precisely the case the ADR names, arriving through the one
// redirect people use most in scripts.
func isTerminal(w io.Writer) bool {
	if os.Getenv(assumeTTYEnv) != "" {
		return true
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return isTerminalFD(f.Fd())
}

// firstRunInstall writes the skill, the hooks, and the stamp — and returns
// EVERY path it wrote, so the caller can name them all. It honours the same
// machine-global `skills`/`hooks` settings the explicit verb honours; it never
// reads a repo config, because first run must not depend on where the user
// happened to be standing.
func firstRunInstall() ([]string, error) {
	gcfg := &store.GlobalConfig{}
	if root, err := store.Root(""); err == nil {
		if c, err := store.LoadGlobalConfig(root); err == nil {
			gcfg = c
		}
	}
	// An explicit machine-global `skills` setting wins; otherwise one copy per
	// detected client (ADR 42). No client detected: write nothing, leave no
	// stamp, so a client installed later still gets its first run.
	var skillDirs []string
	var err error
	if gcfg.Skills != "" {
		skillDirs, err = skills.SkillTargets(gcfg.Skills)
	} else {
		skillDirs, err = skills.AutoSkillTargets()
	}
	if err != nil {
		return nil, err
	}
	if len(skillDirs) == 0 {
		return nil, nil
	}
	hookPlats, err := skills.HookPlatforms(gcfg.Hooks)
	if err != nil {
		return nil, err
	}

	var written []string
	for _, d := range skillDirs {
		if err := skills.InstallDir(d); err != nil {
			return nil, err
		}
		written = append(written, d)
	}
	// Claude always (it is the one CLI with a real prompt-hook API and Devin
	// reads the same file); codex/copilot only when their CLI is on PATH — a
	// hook file for a CLI the user does not have is litter.
	for _, h := range []struct {
		plat    string
		install func() (string, bool, error)
	}{
		{"claude", skills.InstallClaudeHook},
		{"codex", skills.InstallCodexHook},
		{"copilot", skills.InstallCopilotHook},
	} {
		if !hookPlats[h.plat] {
			continue
		}
		if h.plat == "claude" && !skills.ReadsClaudeSettings() {
			continue // no Claude Code or Devin here: no ~/.claude/settings.json litter
		}
		if h.plat != "claude" && !skills.OnPath(h.plat) {
			continue
		}
		p, changed, err := h.install()
		if err != nil {
			continue // a hook we cannot write is not worth failing the verb over
		}
		if changed {
			written = appendUnique(written, p)
		}
	}

	// SessionStart: ADR 42. Fixed text only (the hook emits nothing that
	// varies per run), merged into settings.json only if it parses, never
	// replacing a user's entry. Claude Code reads it natively and Devin reads
	// the same file. Codex gets no hook here: its hooks need a one-time trust
	// step first run cannot perform.
	if hookPlats["claude"] && skills.ReadsClaudeSettings() {
		if p, changed, err := skills.InstallClaudeSessionStart(); err == nil && changed {
			written = appendUnique(written, p)
		}
	}

	// Devin: post-compaction flag + one-shot pointer in its own config.json
	// (verified path, ADR 42). Same safety rules: only if it parses.
	if len(hookPlats) > 0 && skills.OnPath("devin") {
		if p, changed, err := skills.InstallDevinHooks(); err == nil && changed {
			written = appendUnique(written, p)
		}
	}

	stamp, err := firstRunStampPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(stamp), 0o755); err != nil {
		return nil, err
	}
	nb, err := json.MarshalIndent(firstRunStamp{At: time.Now().UTC().Format(time.RFC3339), Paths: written, Seen: skillDirs}, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(stamp, append(nb, '\n'), 0o644); err != nil {
		return nil, err
	}
	return append(written, stamp), nil
}
