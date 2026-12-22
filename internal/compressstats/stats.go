// Package compressstats is the per-session compression numbers (ADR
// 2026-11-27-session-stats). Every PostToolUse compress/passthrough decision and
// every read-lines recovery appends ONE numbers-only line to
// <store root>/compress.ndjson. Never content: the command is recorded as its
// first real word only, sanitized, so a secret in the environment or an argument
// never reaches the file. The command is recorded by name only when it is on a
// fixed known-tools list; any other plain word is recorded as "other", and a
// word containing '/' or any risky character is refused (""). No network, no
// LLM, fail-silent on write.
package compressstats

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	fileName      = "compress.ndjson"
	pruneMarker   = "compress.pruned"
	pruneInterval = time.Hour
	defaultKeep   = 7 // the same default as compress artifacts (compress.DefaultKeepDays)
	maxCommand    = 32
	maxSession    = 64
)

// Event is one line of compress.ndjson. Numbers and sanitized heads only.
type Event struct {
	TS         time.Time `json:"ts"`
	Kind       string    `json:"kind"` // decision | recovery
	Host       string    `json:"host,omitempty"`
	Session    string    `json:"session,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	Command    string    `json:"command,omitempty"`
	Lines      int       `json:"lines,omitempty"`
	BytesIn    int       `json:"bytes_in,omitempty"`    // full text the tool produced
	BytesShown int       `json:"bytes_shown,omitempty"` // what the host showed the model before our hook
	BytesOut   int       `json:"bytes_out,omitempty"`   // what we returned in its place
	Outcome    string    `json:"outcome,omitempty"`     // compressed | passthrough
	Reason     string    `json:"reason,omitempty"`
	Artifact   string    `json:"artifact,omitempty"` // artifact id (basename), never the path
	Spilled    bool      `json:"spilled,omitempty"`  // the host spilled the output and showed a preview
	// Origin (ADR 2026-12-22): "direct" the model reads the result, "script" a
	// program does. Empty on older rows and on hosts that give no signal.
	Origin string `json:"origin,omitempty"`
	Exit   int    `json:"exit,omitempty"` // kind decision, host run: the wrapped command's non-zero exit status

	// Kind "image" (ADR 2026-11-28-image-status): numbers of one image read.
	// Reason is shrunk | small | unsupported | error. Tokens are the vision
	// estimate ceil(w/28)*ceil(h/28), not a tokenizer count.
	FromW        int `json:"from_w,omitempty"`
	FromH        int `json:"from_h,omitempty"`
	ToW          int `json:"to_w,omitempty"`
	ToH          int `json:"to_h,omitempty"`
	TokensBefore int `json:"tokens_before,omitempty"`
	TokensAfter  int `json:"tokens_after,omitempty"`

	// ADR 56 (OCR card): numbers and enums only, never text, a path or the
	// command. Mode is off|shrink|ocr; Engine is os|command; Fallback is why an
	// ocr-mode read became a shrink (an enum such as ocr-no-text); Pct is the
	// copy a later read of the menu opened (100 = the full copy).
	Mode      string `json:"mode,omitempty"`
	Engine    string `json:"engine,omitempty"`
	MS        int    `json:"ms,omitempty"`
	OCRLines  int    `json:"ocr_lines,omitempty"`
	RecPct    int    `json:"rec_pct,omitempty"`
	CardBytes int    `json:"card_bytes,omitempty"`
	Pct       int    `json:"pct,omitempty"`
	Fallback  string `json:"fallback,omitempty"`
}

// ImageRow is one image decision as shown by usage --compress.
type ImageRow struct {
	TS           string `json:"ts"`
	Host         string `json:"host,omitempty"`
	Session      string `json:"session,omitempty"`
	From         string `json:"from"`
	To           string `json:"to"`
	TokensBefore int    `json:"tokens_before"`
	TokensAfter  int    `json:"tokens_after"`
	Reason       string `json:"reason"`
}

// ImageSummary totals the image decisions. Tokens are estimates.
type ImageSummary struct {
	Count        int            `json:"count"`
	Reasons      map[string]int `json:"reasons"`
	TokensBefore int            `json:"tokens_before"`
	TokensAfter  int            `json:"tokens_after"`
	TokensSaved  int            `json:"tokens_saved"`
	Recent       []ImageRow     `json:"recent"`
	// Unmarked: image rows with no origin mark, outside the figures above.
	Unmarked *UnmarkedImages `json:"unmarked,omitempty"`
}

// UnmarkedImages totals image rows where we cannot tell whether the model read them.
type UnmarkedImages struct {
	Count        int `json:"count"`
	TokensBefore int `json:"tokens_before"`
	TokensAfter  int `json:"tokens_after"`
}

// ShuntSummary totals the shunt-gate decisions (ADR 2026-12-06). TokensRouted
// is the estimate (bytes/4) of the reads the lead was spared; it is NOT a saving
// until the worker's brief is subtracted, so it is never added to the saved totals.
type ShuntSummary struct {
	Count        int            `json:"count"`
	Denied       int            `json:"denied"`
	Reasons      map[string]int `json:"reasons"`
	TokensRouted int            `json:"tokens_routed"`
}

// Path is the ndjson file under a store root.
func Path(root string) string { return filepath.Join(root, fileName) }

var (
	segmentRE = regexp.MustCompile("&&|\\|\\||[;|&\n()`]")
	safeRE    = regexp.MustCompile(`[^A-Za-z0-9._+-]`)
	assignRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	headRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$`)
	wrappers  = map[string]bool{"env": true, "command": true, "exec": true, "sudo": true,
		"time": true, "nohup": true, "npx": true}
)

// OtherTool is the only bucket for a command that is a plain word but not on
// knownTools. Owner decision: arbitrary command names are never recorded.
const OtherTool = "other"

// knownTools is the fixed list of command names the stats may record by name.
var knownTools = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`go npm npx pnpm yarn node python python3 pytest pip uv cargo make mvn gradle dotnet git docker kubectl terraform rg grep find ls cat tsc jest bun deno zig swift xcodebuild curl wget sed awk head tail wc sort diff tar gcc clang ctx-optimize`) {
		knownTools[n] = true
	}
}

// CommandHead is the first real word of a command, recorded only when it is
// provably a plain word. Allowlist, never a cleanup: the whole command is
// refused ("") if it holds a quote, backslash, < > # ! or any non-ASCII byte;
// a word is accepted only if it already matches headRE, unchanged. Env
// assignments (with =) and wrappers are skipped; a bare flag, or any token
// with : or @, gives "". Anything uncertain is "".
func CommandHead(cmd string) string {
	if strings.ContainsAny(cmd, "'\"`\\<>#!(){}") {
		return ""
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c >= 0x80 || (c < 0x20 && c != '\t' && c != '\n') || c == 0x7f {
			return "" // control bytes (\v \f \r ...) stay inside a bash word
		}
	}
	for _, seg := range segmentRE.Split(cmd, -1) {
		toks := strings.Fields(seg)
		if len(toks) == 0 || toks[0] == "cd" { // a cd segment names no command
			continue
		}
		for _, tok := range toks {
			if strings.ContainsAny(tok, ":@") {
				return ""
			}
			if strings.HasPrefix(tok, "-") {
				if strings.Contains(tok, "=") {
					continue
				}
				return "" // a flag's value may be the next word: never guess
			}
			if strings.Contains(tok, "=") {
				if !assignRE.MatchString(tok) {
					return ""
				}
				continue // env assignment
			}
			if wrappers[tok] {
				continue
			}
			if !headRE.MatchString(tok) {
				return ""
			}
			if knownTools[tok] {
				return tok
			}
			return OtherTool // a plain word we do not know: never recorded by name
		}
	}
	return ""
}

// SessionID keeps a host session id to a safe charset, capped.
func SessionID(s string) string {
	s = safeRE.ReplaceAllString(s, "")
	if len(s) > maxSession {
		s = s[:maxSession]
	}
	return s
}

// Record appends one event and, at most once an hour, prunes events older than
// keepDays (0 = default). Errors are dropped: analytics never fail a hook.
func Record(root string, keepDays int, e Event) {
	if root == "" {
		return
	}
	if e.TS.IsZero() {
		e.TS = time.Now()
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() { // never create a store from a hook
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.OpenFile(Path(root), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = f.Write(append(b, '\n')) // one write per line
		_ = f.Close()
	}
	maybePrune(root, keepDays)
}

func maybePrune(root string, keepDays int) {
	m := filepath.Join(root, pruneMarker)
	if st, err := os.Stat(m); err == nil && time.Since(st.ModTime()) < pruneInterval {
		return
	}
	_ = os.WriteFile(m, nil, 0o600)
	Prune(root, keepDays)
}

// Prune rewrites the file without events older than keepDays (via temp file
// and rename, so a reader never sees a half file).
func Prune(root string, keepDays int) {
	if keepDays <= 0 {
		keepDays = defaultKeep
	}
	cutoff := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour)
	st0, err := os.Stat(Path(root))
	if err != nil {
		return
	}
	in, err := os.Open(Path(root))
	if err != nil {
		return
	}
	defer in.Close()
	var keep bytes.Buffer
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	dropped := false
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.TS.Before(cutoff) {
			dropped = true
			continue
		}
		keep.Write(sc.Bytes())
		keep.WriteByte('\n')
	}
	if sc.Err() != nil || !dropped { // never rewrite from a partial read
		return
	}
	// Best effort: an append that lands between the read and the rename would be
	// lost, so skip the rewrite when the file changed while we read it. The
	// window left is the instant between this check and the rename.
	if st1, err := os.Stat(Path(root)); err != nil || st1.Size() != st0.Size() || !st1.ModTime().Equal(st0.ModTime()) {
		return
	}
	tmp, err := os.CreateTemp(root, ".compress-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(keep.Bytes()); err != nil {
		tmp.Close()
		return
	}
	if tmp.Close() == nil {
		_ = os.Rename(tmp.Name(), Path(root))
	}
}

// CommandStat is one command head's totals.
type CommandStat struct {
	Command    string `json:"command"`
	Count      int    `json:"count"`
	BytesSaved int    `json:"bytes_saved"`
}

// SessionRow is one session's totals. The byte fields cover results the model
// read directly (see Summary).
type SessionRow struct {
	Session       string `json:"session"`
	Host          string `json:"host,omitempty"`
	Decisions     int    `json:"decisions"`
	Compressed    int    `json:"compressed"`
	BytesShown    int    `json:"bytes_shown"`
	BytesOut      int    `json:"bytes_out"`
	BytesGross    int    `json:"bytes_gross"`
	BytesReadBack int    `json:"bytes_read_back"`
	BytesSaved    int    `json:"bytes_saved"` // gross - the read-backs attributed to it
	// GrossOnly: a recovery of this session's artifact carries no session, so
	// some read-back may be missing from this figure.
	GrossOnly  bool `json:"gross_only,omitempty"`
	Recoveries int  `json:"recoveries"`
}

// Unmarked totals the rows where we cannot tell whether the model read them:
// rows with no origin mark (an earlier version, or a host such as Copilot CLI
// that does not say who reads a result). Never part of the saved figure.
type Unmarked struct {
	Decisions  int `json:"decisions"`
	Compressed int `json:"compressed"`
	BytesShown int `json:"bytes_shown"`
	BytesOut   int `json:"bytes_out"`
	BytesCut   int `json:"bytes_cut"` // shown - out; not a saving, the reader is unknown
}

// RunSummary totals the rows written by `ctx-optimize run` (host "run"). They are NOT part of the saved
// numbers: what the host would have shown without run is unknown.
type RunSummary struct {
	Commands   int `json:"commands"`
	Compressed int `json:"compressed"`
	BytesIn    int `json:"bytes_in"`  // full output of the wrapped commands
	BytesOut   int `json:"bytes_out"` // what run printed
}

// Summary is the totals. The byte fields cover ONLY results marked as read by
// the model directly (ADR 2026-12-22): BytesGross = shown - out, BytesReadBack
// = what recoveries of those artifacts printed, BytesSaved = gross - read back
// (it can be negative). Ratio = out / shown (1 means nothing saved).
// EstTokensSaved = saved / 4: an estimate at 4 bytes per token, not a tokenizer count.
type Summary struct {
	// Audit is "on" or "off": the measurement switch as the caller resolved it
	// (not read from the file). Off means the rows below are old, not current.
	Audit          string         `json:"audit,omitempty"`
	Decisions      int            `json:"decisions"`
	Compressed     int            `json:"compressed"`
	Passthrough    int            `json:"passthrough"`
	Recoveries     int            `json:"recoveries"`
	BytesIn        int            `json:"bytes_in"`
	BytesShown     int            `json:"bytes_shown"`
	BytesOut       int            `json:"bytes_out"`
	BytesGross     int            `json:"bytes_gross"`
	BytesReadBack  int            `json:"bytes_read_back"`
	BytesSaved     int            `json:"bytes_saved"`
	GrossOnly      bool           `json:"gross_only,omitempty"`
	ScriptInternal int            `json:"script_internal,omitempty"` // results left with a script, never saved
	Unmarked       *Unmarked      `json:"unmarked,omitempty"`
	Ratio          float64        `json:"ratio"`
	EstTokensSaved int            `json:"est_tokens_saved"`
	TokenEstimate  string         `json:"token_estimate"`
	PassthroughWhy map[string]int `json:"passthrough_reasons"`
	TopCommands    []CommandStat  `json:"top_commands"`
	Sessions       []SessionRow   `json:"sessions"`
	FirstEvent     string         `json:"first_event,omitempty"`
	LastEvent      string         `json:"last_event,omitempty"`
	Images         *ImageSummary  `json:"images,omitempty"`
	Run            *RunSummary    `json:"run,omitempty"`
	Shunt          *ShuntSummary  `json:"shunt,omitempty"`
	Session        string         `json:"session_filter,omitempty"`
	File           string         `json:"file"`
}

// isArtifactRead: a tool call that read a saved original back (hooks record the
// artifact and the bytes the model received).
func isArtifactRead(e Event) bool {
	return e.Reason == "artifact-read" && e.Artifact != ""
}

func dims(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	return strconv.Itoa(w) + "x" + strconv.Itoa(h)
}

// Summarize folds compress.ndjson into totals. A missing file is zero totals;
// it never writes. session != "" keeps only that session's decisions and the
// recoveries whose artifact that session produced.
func Summarize(root, session string) (*Summary, error) {
	sum := &Summary{PassthroughWhy: map[string]int{}, TokenEstimate: "bytes / 4", Session: session, File: Path(root)}
	f, err := os.Open(Path(root))
	if err != nil {
		if os.IsNotExist(err) {
			return sum, nil
		}
		return nil, err
	}
	defer f.Close()
	var evs []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			evs = append(evs, e)
		}
	}
	// artifact id → the session that produced it, so a recovery (no payload)
	// can be attributed to a session.
	// Artifacts are content-addressed, so two sessions can produce the same one:
	// keep every producing session, never just the last one.
	artSess := map[string]map[string]bool{}
	direct := map[string]map[string]bool{} // the same, for artifacts a model was shown
	note := func(m map[string]map[string]bool, art, id string) {
		if m[art] == nil {
			m[art] = map[string]bool{}
		}
		m[art][id] = true
	}
	for _, e := range evs {
		if e.Kind == "decision" && e.Artifact != "" && !isArtifactRead(e) {
			note(artSess, e.Artifact, e.Session)
			if e.Origin == "direct" && e.Host != "run" {
				note(direct, e.Artifact, e.Session)
			}
		}
	}
	// what the model was shown of each artifact's call: one read back never subtracts more
	artShown := map[string]int{}
	for _, e := range evs {
		if e.Kind == "decision" && e.Artifact != "" && !isArtifactRead(e) {
			artShown[e.Artifact] = max(artShown[e.Artifact], e.BytesShown)
		}
	}
	cmds := map[string]*CommandStat{}
	sess := map[string]*SessionRow{}
	row := func(id, host string) *SessionRow {
		r := sess[id]
		if r == nil {
			r = &SessionRow{Session: id, Host: host}
			sess[id] = r
		}
		// a session is named after its agent host, not after a `run` it made
		if host != "" && host != "run" && (r.Host == "" || r.Host == "run") {
			r.Host = host
		}
		return r
	}
	for _, e := range evs {
		if !e.TS.IsZero() {
			d := e.TS.Format("2006-01-02")
			if sum.FirstEvent == "" || d < sum.FirstEvent {
				sum.FirstEvent = d
			}
			if d > sum.LastEvent {
				sum.LastEvent = d
			}
		}
		switch e.Kind {
		case "decision":
			if session != "" && e.Session != session {
				continue
			}
			if e.Host == "run" {
				if sum.Run == nil {
					sum.Run = &RunSummary{}
				}
				sum.Run.Commands++
				sum.Run.BytesIn += e.BytesIn
				sum.Run.BytesOut += e.BytesOut
				if e.Outcome == "compressed" {
					sum.Run.Compressed++
				}
			}
			saved := 0 // only a result the model read directly counts
			sum.Decisions++
			sum.BytesIn += e.BytesIn
			r := row(e.Session, e.Host)
			r.Decisions++
			switch {
			case e.Host == "run": // its own section: what the host would have shown is unknown
			case isArtifactRead(e) && e.Origin == "direct":
				// a Read or cat of a saved original: read back, not a new result
				if direct[e.Artifact] != nil {
					n := min(e.BytesShown, artShown[e.Artifact])
					sum.Recoveries++
					r.Recoveries++
					sum.BytesReadBack += n
					r.BytesReadBack += n
				}
			case e.Origin == "direct":
				saved = e.BytesShown - e.BytesOut
				sum.BytesShown += e.BytesShown
				sum.BytesOut += e.BytesOut
				sum.BytesGross += saved
				r.BytesShown += e.BytesShown
				r.BytesOut += e.BytesOut
				r.BytesGross += saved
			case e.Origin == "script":
				sum.ScriptInternal++
			default:
				if sum.Unmarked == nil {
					sum.Unmarked = &Unmarked{}
				}
				u := sum.Unmarked
				u.Decisions++
				u.BytesShown += e.BytesShown
				u.BytesOut += e.BytesOut
				u.BytesCut += e.BytesShown - e.BytesOut
				if e.Outcome == "compressed" {
					u.Compressed++
				}
			}
			if e.Outcome == "compressed" {
				sum.Compressed++
				r.Compressed++
			} else {
				sum.Passthrough++
				sum.PassthroughWhy[e.Reason]++
			}
			if e.Command != "" {
				c := cmds[e.Command]
				if c == nil {
					c = &CommandStat{Command: e.Command}
					cmds[e.Command] = c
				}
				c.Count++
				c.BytesSaved += saved
			}
		case "image":
			if session != "" && e.Session != session {
				continue
			}
			if sum.Images == nil {
				sum.Images = &ImageSummary{Reasons: map[string]int{}}
			}
			im := sum.Images
			im.Count++
			im.Reasons[e.Reason]++
			// an image read inside a script still reaches the model (ADR 2026-12-22), so
			// "script" counts; only a row with no mark at all is kept apart
			if e.Origin == "" {
				if im.Unmarked == nil {
					im.Unmarked = &UnmarkedImages{}
				}
				im.Unmarked.Count++
				im.Unmarked.TokensBefore += e.TokensBefore
				im.Unmarked.TokensAfter += e.TokensAfter
			} else {
				im.TokensBefore += e.TokensBefore
				im.TokensAfter += e.TokensAfter
			}
			im.Recent = append(im.Recent, ImageRow{TS: e.TS.Format(time.RFC3339), Host: e.Host, Session: e.Session,
				From: dims(e.FromW, e.FromH), To: dims(e.ToW, e.ToH), TokensBefore: e.TokensBefore, TokensAfter: e.TokensAfter, Reason: e.Reason})
			if len(im.Recent) > 10 {
				im.Recent = im.Recent[len(im.Recent)-10:]
			}
		case "shunt":
			if session != "" && e.Session != session {
				continue
			}
			if sum.Shunt == nil {
				sum.Shunt = &ShuntSummary{Reasons: map[string]int{}}
			}
			sum.Shunt.Count++
			sum.Shunt.Reasons[e.Reason]++
			if e.Reason == "denied" {
				sum.Shunt.Denied++
				sum.Shunt.TokensRouted += e.TokensBefore
			}
		case "recovery":
			owners, shown := artSess[e.Artifact], direct[e.Artifact]
			switch {
			case e.Session != "": // the recovery says who read it back
				if session != "" && e.Session != session {
					continue
				}
				sum.Recoveries++
				r := row(e.Session, "")
				r.Recoveries++
				if shown != nil {
					sum.BytesReadBack += e.BytesOut
					r.BytesReadBack += e.BytesOut
				}
			case session != "":
				if !owners[session] {
					continue
				}
				sum.Recoveries++
				row(session, "").Recoveries++
				if shown[session] {
					sum.GrossOnly = true
					row(session, "").GrossOnly = true
				}
			default:
				sum.Recoveries++
				if len(owners) == 0 {
					row("", "").Recoveries++
				}
				for o := range owners {
					row(o, "").Recoveries++
				}
				if shown != nil {
					sum.BytesReadBack += e.BytesOut // the total is still right
					for o := range shown {
						row(o, "").GrossOnly = true
					}
				}
			}
		}
	}
	// GrossOnly leaves what IS attributed subtracted: only the unattributed reads are missing
	sum.BytesSaved = sum.BytesGross - sum.BytesReadBack
	for _, r := range sess {
		r.BytesSaved = r.BytesGross - r.BytesReadBack
	}
	if sum.BytesShown > 0 {
		sum.Ratio = float64(sum.BytesOut) / float64(sum.BytesShown)
	}
	sum.EstTokensSaved = sum.BytesSaved / 4
	if sum.Images != nil {
		sum.Images.TokensSaved = sum.Images.TokensBefore - sum.Images.TokensAfter
	}
	for _, c := range cmds {
		sum.TopCommands = append(sum.TopCommands, *c)
	}
	sort.Slice(sum.TopCommands, func(i, j int) bool {
		a, b := sum.TopCommands[i], sum.TopCommands[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Command < b.Command
	})
	if len(sum.TopCommands) > 10 {
		sum.TopCommands = sum.TopCommands[:10]
	}
	for _, r := range sess {
		sum.Sessions = append(sum.Sessions, *r)
	}
	sort.Slice(sum.Sessions, func(i, j int) bool {
		a, b := sum.Sessions[i], sum.Sessions[j]
		if a.BytesSaved != b.BytesSaved {
			return a.BytesSaved > b.BytesSaved
		}
		return a.Session < b.Session
	})
	return sum, sc.Err()
}
