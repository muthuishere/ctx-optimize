// Package delegate is the bounded worker loop behind `ctx-optimize delegate`
// (ADR 43, issue #31). guard.go is pure stdlib: the path and command policy
// applied to every tool call before it runs. It is a GUARDRAIL, not a sandbox:
// a worker with write + an allowed test command runs its own code with the
// user's privileges.
package delegate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Guard decides whether one tool call may run.
type Guard struct {
	Workspace  string // canonical absolute path
	AllowShell bool
	ShellAllow [][]string // argv prefixes
	Deny       []string   // canonical directories the worker may never touch (its own state dir)
}

// NewGuard canonicalises the workspace and parses the shell allowlist.
func NewGuard(workspace string, allowShell bool, shellAllow []string) (*Guard, error) {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace: %w", err)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("workspace %q is not a directory", workspace)
	}
	g := &Guard{Workspace: real, AllowShell: allowShell}
	for _, s := range shellAllow {
		g.ShellAllow = append(g.ShellAllow, strings.Fields(s))
	}
	return g, nil
}

// allowedTools is every tool the worker may call; webfetch and question are
// absent on purpose (also disabled in the toolkit).
var allowedTools = map[string]bool{
	"read": true, "write": true, "edit": true, "grep": true, "glob": true,
	"apply_patch": true, "todowrite": true, "bash": true,
}

// Check returns "" when the call may run, else the reason it is refused.
func (g *Guard) Check(tool string, args map[string]any) string {
	if !allowedTools[tool] {
		return "tool " + tool + " is not available to the worker"
	}
	str := func(k string) string { s, _ := args[k].(string); return s }
	switch tool {
	case "read", "write", "edit":
		return g.checkPath(str("path"))
	case "grep", "glob":
		if p := str("path"); p != "" {
			return g.checkPath(p)
		}
	case "apply_patch":
		for _, p := range patchPaths(str("patchText")) {
			if r := g.checkPath(p); r != "" {
				return r
			}
		}
	case "bash":
		return g.checkShell(str("command"), str("workdir"))
	}
	return ""
}

// patchRe matches the file headers of the apply_patch format.
var patchRe = regexp.MustCompile(`(?mi)^\s*\*\*\*\s*(?:Add File|Update File|Delete File|Move to)\s*:\s*(.+?)\s*$`)

func patchPaths(text string) []string {
	var out []string
	for _, m := range patchRe.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// checkPath refuses a path whose canonical form is outside the workspace or
// names a secret-bearing location.
func (g *Guard) checkPath(p string) string {
	if p == "" {
		return "empty path"
	}
	// `..` AFTER a symlink resolves differently in the OS than after Clean:
	// refuse any parent segment outright rather than reasoning about it.
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator }) {
		if seg == ".." {
			return "path contains a parent-directory segment"
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(g.Workspace, p)
	}
	p = filepath.Clean(p)
	real := canonical(p)
	rel, err := filepath.Rel(g.Workspace, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "path is outside the workspace"
	}
	if denied(rel) {
		return "path is a protected location (secrets/credentials)"
	}
	if g.insideDeny(real) {
		return "path is inside the delegate state directory"
	}
	return ""
}

// canonical resolves symlinks on the longest existing prefix, so a
// not-yet-created file below a symlinked directory is still judged by where
// it would really land.
func canonical(p string) string {
	cur, tail := p, ""
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, tail)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

var deniedDirs = map[string]bool{".git": true, ".ssh": true, ".aws": true, ".gnupg": true, ".kube": true, ".docker": true}

var deniedNames = map[string]bool{".npmrc": true, ".netrc": true, ".pypirc": true, ".git-credentials": true,
	"credentials.json": true, "credentials": true, "kubeconfig": true, "secrets.yaml": true, "secrets.yml": true}

func denied(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		l := strings.ToLower(part)
		if deniedDirs[l] || deniedNames[l] ||
			strings.HasPrefix(l, ".env") || strings.HasSuffix(l, ".env") ||
			strings.HasPrefix(l, "id_rsa") || strings.HasPrefix(l, "id_ed25519") || strings.HasPrefix(l, "id_ecdsa") {
			return true
		}
		for _, suf := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".tfstate", ".tfvars", ".kdbx"} {
			if strings.HasSuffix(l, suf) {
				return true
			}
		}
	}
	return false
}

// shellMeta is any character that could chain, redirect, substitute or quote.
const shellMeta = ";&|<>$`\n\r\\(){}[]*?~\"'!#"

func (g *Guard) checkShell(cmd, workdir string) string {
	if !g.AllowShell {
		return "shell is disabled (worker.allow_shell is false)"
	}
	if strings.ContainsAny(cmd, shellMeta) {
		return "shell syntax (pipes, chaining, substitution, quotes, redirects) is not allowed"
	}
	argv := strings.Fields(cmd)
	if len(argv) == 0 {
		return "empty command"
	}
	// An allowed command can still be pointed at the outside world or at other
	// programs by its own flags: refuse the ones that write outside the
	// workspace or run another executable, and any absolute or parent path.
	for _, tok := range argv[1:] {
		if strings.HasPrefix(tok, "-") {
			name := strings.ToLower(strings.TrimLeft(tok, "-"))
			if i := strings.IndexByte(name, '='); i >= 0 {
				name = name[:i]
			}
			if badFlags[name] || strings.HasPrefix(name, "test.") {
				return "flag " + tok + " is not allowed for worker commands"
			}
		}
		if strings.HasPrefix(tok, "/") || strings.Contains(tok, "=/") || hasParentSeg(tok) {
			return "absolute or parent paths are not allowed in worker commands"
		}
	}
	ok := false
	for _, pre := range g.ShellAllow {
		if len(argv) >= len(pre) && equal(argv[:len(pre)], pre) {
			ok = true
			break
		}
	}
	if !ok {
		return "command is not on the worker's allowlist"
	}
	if workdir != "" {
		return g.checkPath(workdir)
	}
	return ""
}

// badFlags are matched after stripping any number of leading dashes, so
// -exec, --exec and -exec=x are the same flag.
var badFlags = map[string]bool{"o": true, "c": true, "exec": true, "toolexec": true, "vettool": true,
	"coverprofile": true, "cpuprofile": true, "memprofile": true, "blockprofile": true, "mutexprofile": true,
	"trace": true, "outputdir": true, "script-shell": true, "overlay": true, "modfile": true, "pkgdir": true,
	"cover": true, "coverpkg": true, "work": true, "x": true,
	"ldflags": true, "gcflags": true, "asmflags": true, "gccgoflags": true, "compiler": true, "args": true}

func hasParentSeg(tok string) bool {
	for _, seg := range strings.FieldsFunc(tok, func(r rune) bool { return r == '/' || r == '\\' || r == '=' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

func equal(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// hitRe finds the "<path>:<line>:" (match) and "<path>-<line>-" (context)
// separators of grep output. A path can itself contain such text, so EVERY
// candidate prefix is judged, not only the first.
var hitRe = regexp.MustCompile(`[:-]\d+[:-]`)

// FilterOutput drops lines of a grep/glob result that come from protected
// files or from the delegate state directory, so a pattern search cannot read
// a .env or a transcript that lives inside the workspace.
func (g *Guard) FilterOutput(tool, out string) string { return g.FilterOutputAt(tool, "", out) }

// FilterOutputAt is FilterOutput for a search rooted at root (the tool's `path`
// argument, workspace-relative or absolute; "" = the workspace). ToolNexus
// prints paths relative to that root, so they are resolved against it.
func (g *Guard) FilterOutputAt(tool, root, out string) string {
	if tool != "grep" && tool != "glob" {
		return out
	}
	base := g.Workspace
	if root != "" {
		base = root
		if !filepath.IsAbs(base) {
			base = filepath.Join(g.Workspace, base)
		}
		base = filepath.Clean(base)
	}
	var keep []string
	for _, line := range strings.Split(out, "\n") {
		if g.protectedLine(tool, base, line) {
			continue
		}
		keep = append(keep, line)
	}
	return strings.Join(keep, "\n")
}

func (g *Guard) protectedLine(tool, base, line string) bool {
	cands := []string{line}
	if tool == "grep" {
		cands = nil
		for _, m := range hitRe.FindAllStringIndex(line, -1) {
			cands = append(cands, line[:m[0]])
		}
		if i := strings.Index(line, ":"); i > 0 {
			cands = append(cands, line[:i])
		}
		if len(cands) == 0 {
			cands = []string{line}
		}
	}
	for _, c := range cands {
		if g.protectedPath(base, c) {
			return true
		}
	}
	return false
}

func (g *Guard) protectedPath(base, p string) bool {
	if p == "" {
		return false
	}
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(base, abs)
	}
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(g.Workspace, abs)
	if err != nil {
		rel = p
	}
	if denied(rel) || denied(p) {
		return true
	}
	if g.insideDeny(abs) {
		return true
	}
	for _, d := range g.Deny {
		if tailMatches(d, p) {
			return true
		}
	}
	return false
}

// insideDeny reports whether p is a denied directory or below one, by FILE
// IDENTITY (os.SameFile on every existing ancestor), not by comparing text:
// macOS and Windows disks ignore case, so "Store/DELEGATE" is the same
// directory as "store/delegate" and a string compare would miss it.
func (g *Guard) insideDeny(p string) bool {
	if len(g.Deny) == 0 {
		return false
	}
	var denyInfo []os.FileInfo
	for _, d := range g.Deny {
		if fi, err := os.Stat(d); err == nil {
			denyInfo = append(denyInfo, fi)
		}
	}
	for cur := filepath.Clean(p); ; {
		if fi, err := os.Stat(cur); err == nil {
			for _, di := range denyInfo {
				if os.SameFile(fi, di) {
					return true
				}
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	// textual fallback (a deny dir that does not exist yet), case-insensitive
	for _, d := range g.Deny {
		if r, err := filepath.Rel(strings.ToLower(d), strings.ToLower(p)); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// tailMatches is the root-agnostic backstop: whatever directory the search was
// rooted at, a printed path whose leading directories equal the END of a
// denied directory (e.g. "delegate/w-1.json" for <ws>/store/delegate) is
// dropped. It over-drops same-named directories elsewhere, which is the safe side.
func tailMatches(deny, p string) bool {
	dir := filepath.ToSlash(filepath.Dir(filepath.Clean(p)))
	if dir == "." || dir == "/" {
		return false
	}
	cd := strings.Split(strings.Trim(dir, "/"), "/")
	dd := strings.Split(strings.Trim(filepath.ToSlash(deny), "/"), "/")
	for j := 1; j <= len(cd) && j <= len(dd); j++ {
		ok := true
		for k := 0; k < j; k++ {
			if !strings.EqualFold(cd[k], dd[len(dd)-j+k]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}
