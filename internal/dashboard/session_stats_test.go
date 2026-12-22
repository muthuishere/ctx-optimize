package dashboard

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/compressstats"
)

// /api/usage carries the global compression block next to the served counter.
func TestUsageCarriesCompressBlock(t *testing.T) {
	root := t.TempDir()
	compressstats.Record(root, 7, compressstats.Event{Kind: "decision", Origin: "direct", Session: "s1", Host: "claude",
		Command: "make", Outcome: "compressed", Reason: "compressed", BytesIn: 5000, BytesShown: 4000, BytesOut: 500})
	s := &server{root: root}
	rec := httptest.NewRecorder()
	s.handleUsage(rec, httptest.NewRequest("GET", "/api/usage?module=repo", nil))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Compress struct {
			Decisions  int `json:"decisions"`
			BytesSaved int `json:"bytes_saved"`
		} `json:"compress"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Compress.Decisions != 1 || got.Compress.BytesSaved != 3500 {
		t.Fatalf("compress block wrong: %+v", got.Compress)
	}
}
