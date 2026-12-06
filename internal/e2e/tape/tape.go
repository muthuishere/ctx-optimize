// Package tape is the cassette format e2e.tape/v1: JSON lines, a header first, then one
// exchange per model request. Request headers and request bodies are never stored; response
// headers are allowlisted; response bodies pass Scrub.
package tape

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Schema is the first field of every tape's header line.
const Schema = "e2e.tape/v1"

// Header is the first line of a tape.
type Header struct {
	Kind        string `json:"kind"` // always "header"
	Schema      string `json:"schema"`
	Wire        string `json:"wire,omitempty"`
	Host        string `json:"host,omitempty"`
	HostVersion string `json:"host_version,omitempty"`
	Note        string `json:"note,omitempty"`
}

// Chunk is one piece of a response body (one SSE event when recorded by this package).
type Chunk struct {
	DelayMs int64  `json:"delay_ms,omitempty"`
	Data    string `json:"data"`
}

// Exchange is one recorded request/response pair. ToolResults is the NORMALISED text of every
// tool result the host sent in the request: the strict-replay comparison target.
type Exchange struct {
	Kind        string            `json:"kind"` // always "exchange"
	Key         string            `json:"key"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Status      int               `json:"status"`
	Header      map[string]string `json:"header,omitempty"`
	Chunks      []Chunk           `json:"chunks,omitempty"`
	ToolResults []string          `json:"tool_results,omitempty"`
	// Calls are the tool calls the reply asks for (id, name, normalised arguments), so a replayed
	// run's trace names them exactly as the recorded one did.
	Calls []Call `json:"calls,omitempty"`
}

// Call is one tool call a recorded reply carries.
type Call struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input string `json:"input,omitempty"`
}

// Tape is a header plus its exchanges in recorded order.
type Tape struct {
	Header    Header
	Exchanges []Exchange
}

// KeepHeaders is the response-header allowlist: nothing else is ever stored.
var KeepHeaders = []string{"Content-Type", "Retry-After", "Cache-Control"}

var redact = []*regexp.Regexp{
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._-]{16,}`),
	regexp.MustCompile(`gh[opsu]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{30,}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`),
}

// Scrub replaces credential-shaped substrings with [REDACTED].
func Scrub(s string) string {
	for _, re := range redact {
		s = re.ReplaceAllString(s, "[REDACTED]")
	}
	return s
}

// HasCredential reports whether s still contains something credential-shaped (the post-write check).
func HasCredential(s string) bool {
	for _, re := range redact {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// Write encodes the tape as JSON lines. It refuses to write a tape that still holds a credential.
func (t *Tape) Write(w io.Writer) error {
	h := t.Header
	h.Kind, h.Schema = "header", Schema
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(h); err != nil {
		return err
	}
	for i := range t.Exchanges {
		e := t.Exchanges[i]
		e.Kind = "exchange"
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	if HasCredential(buf.String()) {
		return fmt.Errorf("tape: refusing to write: a credential-shaped string survived scrubbing")
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// Read decodes a tape. It refuses a missing header and an unknown major schema version.
func Read(r io.Reader) (*Tape, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 128<<20)
	t := &Tape{}
	first := true
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if first {
			first = false
			if err := json.Unmarshal(line, &t.Header); err != nil || t.Header.Kind != "header" {
				return nil, fmt.Errorf("tape: first line is not a header (a tape starts with {\"kind\":\"header\",\"schema\":%q})", Schema)
			}
			if !strings.HasPrefix(t.Header.Schema, "e2e.tape/v1") {
				return nil, fmt.Errorf("tape: unsupported schema %q (this reader understands %s)", t.Header.Schema, Schema)
			}
			continue
		}
		var e Exchange
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("tape: bad exchange line: %v", err)
		}
		if e.Kind != "exchange" {
			return nil, fmt.Errorf("tape: unexpected line kind %q", e.Kind)
		}
		t.Exchanges = append(t.Exchanges, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if first {
		return nil, fmt.Errorf("tape: empty file")
	}
	return t, nil
}
