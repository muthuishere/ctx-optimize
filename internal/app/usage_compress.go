package app

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// cmdUsage prints the compression numbers (ADR 2026-11-27-session-stats):
//
//	usage --compress [--json] [--session ID]
func cmdUsage(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if !f.bools["compress"] {
		return fmt.Errorf("usage: ctx-optimize usage --compress [--json] [--session ID]")
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	if f.bools["session"] {
		return fmt.Errorf("usage: --session needs an ID")
	}
	sess := compressstats.SessionID(f.strs["session"])
	if f.strs["session"] != "" && sess == "" {
		return fmt.Errorf("usage: --session ID has no usable characters")
	}
	sum, err := compressstats.Summarize(root, sess)
	if err != nil {
		return err
	}
	sum.Audit = "off"
	if auditOn(root) {
		sum.Audit = "on"
	}
	if f.bools["json"] {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(sum)
	}
	printCompressSummary(stdout, sum)
	return nil
}

func printCompressSummary(w io.Writer, s *compressstats.Summary) {
	scope := "all sessions"
	if s.Session != "" {
		scope = "session " + s.Session
	}
	fmt.Fprintf(w, "compression · %s · %s\n", scope, s.File)
	if s.Audit == "off" {
		if s.Decisions == 0 && s.Recoveries == 0 && (s.Images == nil || s.Images.Count == 0) && s.Shunt == nil {
			fmt.Fprintf(w, "audit is OFF: no numbers are being collected, so there is nothing to show. %s\n", AuditOnHint)
			return
		}
		fmt.Fprintf(w, "audit is OFF: nothing new is recorded; the numbers below are older rows from when it was on. %s\n", AuditOnHint)
	}
	if s.Decisions == 0 && s.Recoveries == 0 {
		fmt.Fprintln(w, "no compression decisions recorded yet")
		printImageSummary(w, s.Images)
		printShuntSummary(w, s.Shunt)
		return
	}
	fmt.Fprintf(w, "decisions %d (compressed %d, passthrough %d) · recoveries %d\n",
		s.Decisions, s.Compressed, s.Passthrough, s.Recoveries)
	fmt.Fprintf(w, "read by the model: bytes shown %s -> out %s · ratio %.3f\n", human(s.BytesShown), human(s.BytesOut), s.Ratio)
	if s.GrossOnly {
		fmt.Fprintf(w, "saved: gross %s - read back %s = %s (some recoveries carry no session and are not subtracted)\n", human(s.BytesGross), human(s.BytesReadBack), human(s.BytesSaved))
	} else {
		fmt.Fprintf(w, "saved: gross %s - read back %s = net %s\n", human(s.BytesGross), human(s.BytesReadBack), human(s.BytesSaved))
	}
	fmt.Fprintf(w, "est tokens saved ~%d (bytes/4, an estimate, not a tokenizer count)\n", s.EstTokensSaved)
	if s.ScriptInternal > 0 {
		fmt.Fprintf(w, "script-internal: %d result(s) read by a script, left untouched; never counted as saved\n", s.ScriptInternal)
	}
	if u := s.Unmarked; u != nil {
		fmt.Fprintf(w, "rows where we cannot tell whether the model read them (written by an earlier version, or by a host such as Copilot CLI that does not say): %d decisions, %d compressed, %s -> %s; not counted\n",
			u.Decisions, u.Compressed, human(u.BytesShown), human(u.BytesOut))
	}
	if r := s.Run; r != nil {
		fmt.Fprintf(w, "run: %d command(s), %s of output -> %s printed, the full copies kept as artifacts; not counted as saved (the host might have shown less)\n",
			r.Commands, human(r.BytesIn), human(r.BytesOut))
	}
	if len(s.PassthroughWhy) > 0 {
		var parts []string
		for r, n := range s.PassthroughWhy {
			parts = append(parts, fmt.Sprintf("%s %d", r, n))
		}
		sort.Strings(parts)
		fmt.Fprintf(w, "passthrough reasons: %s\n", strings.Join(parts, ", "))
	}
	if len(s.TopCommands) > 0 {
		fmt.Fprintln(w, "top commands (saved = gross, results the model read):")
		for _, c := range s.TopCommands {
			fmt.Fprintf(w, "  %-20s %4d decisions  saved %s\n", c.Command, c.Count, human(c.BytesSaved))
		}
	}
	printImageSummary(w, s.Images)
	printShuntSummary(w, s.Shunt)
	if s.Session == "" && len(s.Sessions) > 0 {
		fmt.Fprintln(w, "sessions:")
		for _, r := range s.Sessions {
			id := r.Session
			if id == "" {
				id = "(no session id)"
			}
			kind := "net"
			if r.GrossOnly {
				kind = "some read-backs unattributed"
			}
			fmt.Fprintf(w, "  %-24s %-6s %4d decisions  saved %s (%s)  recoveries %d\n",
				id, r.Host, r.Decisions, human(r.BytesSaved), kind, r.Recoveries)
		}
	}
}

// printImageSummary shows the image-read decisions (ADR 2026-11-28-image-status).
func printImageSummary(w io.Writer, im *compressstats.ImageSummary) {
	if im == nil {
		return
	}
	var parts []string
	for r, n := range im.Reasons {
		parts = append(parts, fmt.Sprintf("%s %d", r, n))
	}
	sort.Strings(parts)
	fmt.Fprintf(w, "images %d (%s)\n", im.Count, strings.Join(parts, ", "))
	fmt.Fprintf(w, "image tokens, estimated, not checked against what the model was billed: %d -> %d, ~%d fewer (ceil(w/28)*ceil(h/28); never added to text saved; no saving is claimed for Gemini models)\n",
		im.TokensBefore, im.TokensAfter, im.TokensSaved)
	if u := im.Unmarked; u != nil {
		fmt.Fprintf(w, "image rows where we cannot tell whether the model read them: %d, estimated %d -> %d tokens; not in the line above\n", u.Count, u.TokensBefore, u.TokensAfter)
	}
	for _, r := range im.Recent {
		fmt.Fprintf(w, "  %-6s %-9s %9s -> %-9s tokens %d -> %d\n", r.Host, r.Reason, r.From, r.To, r.TokensBefore, r.TokensAfter)
	}
}

// human formats a byte count for a terminal line.
func human(n int) string {
	if n < 0 {
		return "-" + human(-n)
	}
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// printShuntSummary is the one shunt line: how many whole reads were routed to
// the worker and the lead tokens they would have cost. Not counted as saved:
// the worker's brief is not subtracted here (the benchmark measures that).
func printShuntSummary(w io.Writer, sh *compressstats.ShuntSummary) {
	if sh == nil || sh.Count == 0 {
		return
	}
	var parts []string
	for r, n := range sh.Reasons {
		parts = append(parts, fmt.Sprintf("%s %d", r, n))
	}
	sort.Strings(parts)
	fmt.Fprintf(w, "shunt: %d large read(s) seen, %d denied and routed to the worker (~%d lead tokens not read whole; not counted as saved, the worker's brief is not subtracted) · %s\n",
		sh.Count, sh.Denied, sh.TokensRouted, strings.Join(parts, ", "))
}
