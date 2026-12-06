package tape

import (
	"bytes"
	"strings"
	"testing"
)

func TestRoundTripAndSchema(t *testing.T) {
	in := &Tape{Header: Header{Wire: "anthropic-messages", Host: "claude", HostVersion: "2.1.337"}, Exchanges: []Exchange{
		{Key: "POST /v1/messages tools=true tool_results=0", Method: "POST", Path: "/v1/messages", Status: 200,
			Header: map[string]string{"Content-Type": "text/event-stream"}, Chunks: []Chunk{{Data: "event: a\n\n"}, {Data: "event: b\n\n"}}, ToolResults: []string{"x"}}}}
	var buf bytes.Buffer
	if err := in.Write(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), `{"kind":"header","schema":"e2e.tape/v1"`) {
		t.Fatalf("header must lead with kind+schema: %s", buf.String()[:80])
	}
	out, err := Read(&buf)
	if err != nil || len(out.Exchanges) != 1 || out.Exchanges[0].Chunks[1].Data != "event: b\n\n" || out.Header.Host != "claude" {
		t.Fatalf("round trip: %v %+v", err, out)
	}
}

func TestReadRefusesUnknownVersionAndMissingHeader(t *testing.T) {
	if _, err := Read(strings.NewReader(`{"kind":"header","schema":"e2e.tape/v2"}` + "\n")); err == nil || !strings.Contains(err.Error(), "unsupported schema") {
		t.Fatalf("v2 must be refused: %v", err)
	}
	if _, err := Read(strings.NewReader(`{"kind":"exchange","key":"k"}` + "\n")); err == nil {
		t.Fatal("a tape with no header must be refused")
	}
	if _, err := Read(strings.NewReader("")); err == nil {
		t.Fatal("an empty tape must be refused")
	}
}

func TestScrubAndWriteRefusesCredentials(t *testing.T) {
	for _, s := range []string{"sk-ant-api03-ABCDEFGHIJKLMNOPQRSTUV", "Bearer abcdefghijklmnopqrstuvwxyz0123", "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnop"} {
		if got := Scrub("x " + s + " y"); strings.Contains(got, s) || !strings.Contains(got, "[REDACTED]") {
			t.Errorf("not scrubbed: %q -> %q", s, got)
		}
	}
	// a tape that still holds a credential (not passed through Scrub) is refused at write time
	bad := &Tape{Exchanges: []Exchange{{Key: "k", Chunks: []Chunk{{Data: "token sk-ant-api03-ABCDEFGHIJKLMNOPQRSTUV"}}}}}
	if err := bad.Write(&bytes.Buffer{}); err == nil {
		t.Fatal("Write must refuse a credential-shaped string")
	}
}

func TestNormalizer(t *testing.T) {
	n := NewNormalizer("/tmp/ctxe2e-abc")
	got := n.Apply("cwd=/tmp/ctxe2e-abc/proj id=3F2504E0-4F89-41D3-9A0C-0305E82C3301 again 3f2504e0-4f89-41d3-9a0c-0305e82c3301 other 11111111-2222-3333-4444-555555555555 at 2026-12-06T06:17:07.162Z")
	want := "cwd=${ROOT}/proj id=${uuid_1} again ${uuid_1} other ${uuid_2} at ${ts}"
	if got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
	var nilN *Normalizer
	if nilN.Apply("a 2026-12-06T06:17:07Z") != "a ${ts}" {
		t.Fatal("nil normalizer must still normalise ids and timestamps")
	}
}
