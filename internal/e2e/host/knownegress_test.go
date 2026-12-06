package host

import (
	"strings"
	"testing"
)

func TestKnownEgressValidateIsExactOnly(t *testing.T) {
	ok := KnownEgress{Kind: EgressLoopback, Target: "localhost:11434", Reason: "r", MinVersion: "2.3.0", MaxVersion: "2.3.0"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (KnownEgress{Kind: EgressProxy, Target: "ab.chatgpt.com:443", Reason: "r", MinVersion: "1", MaxVersion: "2"}).Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]KnownEgress{
		"wildcard host":  {Kind: EgressProxy, Target: "*.chatgpt.com:443", Reason: "r", MinVersion: "1", MaxVersion: "1"},
		"port range":     {Kind: EgressLoopback, Target: "localhost:8000-8010", Reason: "r", MinVersion: "1", MaxVersion: "1"},
		"no port":        {Kind: EgressProxy, Target: "github.com", Reason: "r", MinVersion: "1", MaxVersion: "1"},
		"loopback ip":    {Kind: EgressLoopback, Target: "127.0.0.1:1234", Reason: "r", MinVersion: "1", MaxVersion: "1"},
		"dns":            {Kind: EgressDNS, Target: "aiplatform.googleapis.com:53", Reason: "r", MinVersion: "1", MaxVersion: "1"},
		"remote":         {Kind: EgressRemote, Target: "example.com:443", Reason: "r", MinVersion: "1", MaxVersion: "1"},
		"no reason":      {Kind: EgressProxy, Target: "github.com:443", MinVersion: "1", MaxVersion: "1"},
		"no range":       {Kind: EgressProxy, Target: "github.com:443", Reason: "r"},
		"inverted range": {Kind: EgressProxy, Target: "github.com:443", Reason: "r", MinVersion: "2.0", MaxVersion: "1.9"},
	}
	for name, k := range bad {
		if k.Validate() == nil {
			t.Errorf("%s: %+v was accepted", name, k)
		}
	}
}

func TestKnownEgressCoversItsVersionRangeOnly(t *testing.T) {
	k := KnownEgress{MinVersion: "2.3.0", MaxVersion: "2.10.0"}
	for v, want := range map[string]bool{"2.3.0": true, "2.3": true, "2.9.9": true, "2.10.0": true, "v2.4.1": true, "2.10.1": false, "2.2.9": false, "": false, "next": false} {
		if got := k.Covers(v); got != want {
			t.Errorf("%q: got %v", v, got)
		}
	}
}

func TestEveryAdapterDeclarationIsValid(t *testing.T) {
	for _, a := range All() {
		for _, k := range KnownEgressOf(a) {
			if err := k.Validate(); err != nil {
				t.Errorf("%s: %v", a.Name(), err)
			}
		}
	}
}

func TestSandboxProfileTagsLoopbackAndDNSApart(t *testing.T) {
	p := (&Sandbox{Tag: "ctxe2e-x", AllowPorts: []int{4000}}).Profile()
	order := []string{`(deny network-outbound (with message "ctxe2e-x"))`, `(remote ip "localhost:*") (with message "ctxe2e-x loopback")`,
		`(allow network-outbound (remote ip "localhost:4000"))`, `(with message "ctxe2e-x dns")`}
	last := -1
	for _, s := range order {
		i := strings.Index(p, s)
		if i <= last {
			t.Fatalf("%q missing or out of order (the last matching rule wins):\n%s", s, p)
		}
		last = i
	}
}
