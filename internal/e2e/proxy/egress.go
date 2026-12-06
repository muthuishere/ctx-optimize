package proxy

import (
	"net"
	"net/http"
	"sort"
	"sync"
)

// Deny is a deny-all forward proxy: every CONNECT and every absolute-URI request is answered
// 403 and its target host recorded. It has no TLS code and no CA, so it can never inspect or
// pass anything: pointing a child's HTTP(S)_PROXY at it makes stray egress fail closed and
// leaves an inventory of what the host tried to reach.
type Deny struct {
	ln net.Listener
	mu sync.Mutex
	m  map[string]int
}

// StartDeny listens on 127.0.0.1:0.
func StartDeny() (*Deny, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	d := &Deny{ln: ln, m: map[string]int{}}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := r.Host
		if r.Method != http.MethodConnect && r.URL != nil && r.URL.Host != "" {
			target = r.URL.Host
		}
		d.mu.Lock()
		d.m[target]++
		d.mu.Unlock()
		http.Error(w, "e2e: egress denied", http.StatusForbidden)
	})}
	go func() { _ = srv.Serve(ln) }()
	return d, nil
}

// Addr is the listener's host:port.
func (d *Deny) Addr() string { return d.ln.Addr().String() }

// URL is the value for HTTP_PROXY / HTTPS_PROXY.
func (d *Deny) URL() string { return "http://" + d.ln.Addr().String() }

// Denied returns the refused targets (host:port), sorted.
func (d *Deny) Denied() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for k := range d.m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Close stops the listener.
func (d *Deny) Close() { _ = d.ln.Close() }
