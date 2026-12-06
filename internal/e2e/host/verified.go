package host

// verifiedVersions is the verified-version record: the exact host versions a ctx-e2e run against
// the fake model passed (script and replay, dummy key), with when. A host is "verified" only when
// its INSTALLED version is listed; any other installed version is "unverified" until a run proves
// it and the version is added here in a reviewed diff.
var verifiedVersions = map[string][]string{
	"claude":   {"2.1.337"}, // 2026-12-06
	"codex":    {"0.170.0"}, // 2026-12-06
	"copilot":  {"1.0.117"}, // 2026-12-06
	"opencode": {"2.3.0"},   // 2026-12-06
	"grok":     {"1.0.104"}, // 2026-12-06
	"agy":      {"1.5.25"},  // 2026-12-06
}

// VerifiedVersions returns the record for a host (nil when it has no proven fake-model path).
func VerifiedVersions(name string) []string { return append([]string(nil), verifiedVersions[name]...) }

// deriveStatus sets Status from the record and the installed version (adapters with a fake-model
// path; detect-only hosts keep the status they set).
func deriveStatus(c *Capability) {
	if !c.Installed {
		return // Missing, set by detect
	}
	for _, v := range verifiedVersions[c.Name] {
		if v == c.Version {
			c.Status = Verified
			return
		}
	}
	c.Status = Unverified
	want := verifiedVersions[c.Name]
	c.Reason = "adapter proven on " + join(want) + "; the installed version " + orUnknown(c.Version) +
		" has not been run against the fake model (run it, then add the version to the record in host/verified.go). " + c.Reason
}

func join(v []string) string {
	if len(v) == 0 {
		return "no version"
	}
	out := v[0]
	for _, x := range v[1:] {
		out += ", " + x
	}
	return out
}

func orUnknown(v string) string {
	if v == "" {
		return "(unknown)"
	}
	return v
}
