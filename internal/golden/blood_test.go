// Blood is an embedded language (ADR 2027-01-01-blood-embedded-language).
package golden

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGoldenBloodRepo(t *testing.T) {
	repo := t.TempDir()
	copyTree(t, filepath.Join("testdata", "repos", "blood"), repo)
	storeRoot := t.TempDir()

	gatherWithin(t, 3*time.Second, repo, storeRoot)

	snap := snapshot(t, storeRoot)
	for _, want := range []string{
		"N src/route.blood::Provider.matches | function",
		"N src/route.blood::Provider.label | function",
		"N src/route.blood::FixedClock.now | function",
		"E src/route.blood::route -calls-> src/route.blood::Provider.matches | INFERRED",
		"E src/route_tests.blood::routes by name, v1.5 -calls-> src/route.blood::route | INFERRED",
		"E package.blood -declares-> dep:blood/yaml",
	} {
		mustContain(t, snap, "blood", want)
	}
	// providers.len() is Vec's, not the file's len().
	if strings.Contains(snap, "-calls-> src/route.blood::len | INFERRED") {
		t.Error("a dot call was attributed to a free function of the same name")
	}
	if strings.Contains(snap, "commented_out") {
		t.Error("a commented-out Dep was read")
	}
	checkGolden(t, "blood", snap)

	top := queryTop(t, storeRoot, repo, "route provider", 3)
	checkGolden(t, "blood-queries", "route provider -> "+strings.Join(top, ", ")+"\n")
}
