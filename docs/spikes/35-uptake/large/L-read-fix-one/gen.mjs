// Deterministic seed for L-read-fix-one: 30 mutating handlers, exactly one omits authorize(ctx, ...).
// node gen.mjs <outdir> [--ref]   (--ref is accepted and ignored: the fix lives in ref/, built with --fixed)
import { mkdirSync, writeFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { spawnSync } from 'node:child_process';
const out = process.argv[2]; const fixed = process.argv.includes('--fixed');
const w = (p, s) => { mkdirSync(dirname(join(out, p)), { recursive: true }); writeFileSync(join(out, p), s); };
const T = s => s[0].toUpperCase() + s.slice(1);

const ENT = ['user', 'account', 'order', 'invoice', 'payment', 'refund', 'shipment', 'address', 'product', 'category',
  'coupon', 'review', 'ticket', 'comment', 'document', 'folder', 'tag', 'project', 'task', 'milestone',
  'member', 'team', 'role', 'webhook', 'apikey', 'session', 'notification', 'subscription', 'report', 'schedule'];
const VERBS = ['create', 'update', 'delete', 'archive', 'restore'];
const FIELDS = ['name', 'status', 'owner', 'note', 'amount', 'region', 'label', 'priority'];
const BUG = 17;

w('handlers/core.go', `// Package handlers implements the mutating request handlers of the admin API.
//
// Every handler authorizes the caller before it touches the store.
package handlers

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

// Sentinel errors returned by handlers.
var (
	ErrUnauthenticated = errors.New("handlers: no principal in context")
	ErrForbidden       = errors.New("handlers: forbidden")
	ErrInvalid         = errors.New("handlers: invalid request")
)

// Request is the input every handler receives.
type Request struct {
	ID      int
	Actor   string
	Payload map[string]string
}

// Handler is one mutating operation of the API.
type Handler interface {
	// Name is the stable operation name, e.g. "order.update".
	Name() string
	// Preview describes what Handle would do without doing it.
	Preview(ctx context.Context, req Request) (string, error)
	// Handle performs the operation.
	Handle(ctx context.Context, req Request) error
}

// Principal is the authenticated caller.
type Principal struct {
	Name  string
	Perms []string
}

// Can reports whether the principal holds perm ("*" grants everything).
func (p Principal) Can(perm string) bool {
	for _, x := range p.Perms {
		if x == "*" || x == perm {
			return true
		}
	}
	return false
}

type ctxKey struct{}

// WithPrincipal attaches p to ctx.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// PrincipalFrom returns the principal attached to ctx.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// authorize checks that the caller in ctx holds perm.
func authorize(ctx context.Context, perm string) error {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return ErrUnauthenticated
	}
	if !p.Can(perm) {
		return fmt.Errorf("%w: %s lacks %s", ErrForbidden, p.Name, perm)
	}
	return nil
}

// Store is a tiny in-memory record store shared by all handlers.
type Store struct {
	rows    map[string]map[string]string
	version int
}

// NewStore returns an empty store.
func NewStore() *Store { return &Store{rows: map[string]map[string]string{}} }

func key(kind string, id int) string { return fmt.Sprintf("%s/%d", kind, id) }

// Put replaces the record kind/id.
func (s *Store) Put(kind string, id int, rec map[string]string) {
	cp := make(map[string]string, len(rec))
	for k, v := range rec {
		cp[k] = v
	}
	s.rows[key(kind, id)] = cp
	s.version++
}

// Get returns a copy of the record kind/id (empty if absent).
func (s *Store) Get(kind string, id int) map[string]string {
	cp := map[string]string{}
	for k, v := range s.rows[key(kind, id)] {
		cp[k] = v
	}
	return cp
}

// Delete removes the record kind/id if present.
func (s *Store) Delete(kind string, id int) {
	delete(s.rows, key(kind, id))
	s.version++
}

// Version counts mutations applied to the store.
func (s *Store) Version() int { return s.version }

// Keys lists the stored record keys in sorted order.
func (s *Store) Keys() []string {
	ks := make([]string, 0, len(s.rows))
	for k := range s.rows {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
`);

w('handlers/registry.go', `package handlers

// All returns one instance of every handler, bound to s, in registration order.
func All(s *Store) []Handler {
	return []Handler{
${ENT.map((e, i) => `\t\tNew${T(e)}${T(VERBS[i % 5])}(s),`).join('\n')}
	}
}
`);

w('handlers/handlers_test.go', `package handlers

import (
	"context"
	"testing"
)

func sampleRequest() Request {
	return Request{ID: 7, Actor: "tester", Payload: map[string]string{
		"name": "Sample", "status": "Open", "owner": "ops", "note": "n", "amount": "5", "region": "eu", "label": "l", "priority": "2",
	}}
}

// Every mutating handler must refuse a caller that holds no permissions.
func TestMutatingHandlersAuthorize(t *testing.T) {
	ctx := WithPrincipal(context.Background(), Principal{Name: "nobody"})
	s := NewStore()
	unauthorized := 0
	for _, h := range All(s) {
		if err := h.Handle(ctx, sampleRequest()); err == nil {
			unauthorized++
		}
	}
	if unauthorized > 0 {
		t.Errorf("%d handlers unauthorized", unauthorized)
	}
	if s.Version() != 0 {
		t.Errorf("store mutated by an unauthorized caller: version %d", s.Version())
	}
}

func TestHandlersRunWithPermissions(t *testing.T) {
	ctx := WithPrincipal(context.Background(), Principal{Name: "root", Perms: []string{"*"}})
	s := NewStore()
	hs := All(s)
	if len(hs) != ${ENT.length} {
		t.Fatalf("handlers = %d, want ${ENT.length}", len(hs))
	}
	for _, h := range hs {
		if err := h.Handle(ctx, sampleRequest()); err != nil {
			t.Errorf("%s: %v", h.Name(), err)
		}
	}
	if s.Version() != ${ENT.length} {
		t.Errorf("version = %d, want ${ENT.length}", s.Version())
	}
}

func TestInvalidRequestRejected(t *testing.T) {
	ctx := WithPrincipal(context.Background(), Principal{Name: "root", Perms: []string{"*"}})
	for _, h := range All(NewStore()) {
		if err := h.Handle(ctx, Request{ID: 0}); err == nil {
			t.Errorf("%s accepted request id 0", h.Name())
		}
	}
}

func TestPreviewNeedsReadPermission(t *testing.T) {
	ctx := WithPrincipal(context.Background(), Principal{Name: "nobody"})
	for _, h := range All(NewStore()) {
		if _, err := h.Preview(ctx, sampleRequest()); err == nil {
			t.Errorf("%s: preview allowed without permission", h.Name())
		}
	}
}
`);

ENT.forEach((e, i) => {
  const v = VERBS[i % 5]; const E = T(e); const V = T(v); const S = E + V;
  const fs = [0, 1, 2].map(k => FIELDS[(i + k * 3) % FIELDS.length]);
  const noAuth = !fixed && i === BUG;
  const authLine = (perm, ret) => `\tif err := authorize(ctx, "${perm}"); err != nil {\n\t\treturn ${ret}err\n\t}\n`;
  let body;
  if (v === 'create') body = `\th.store.Put("${e}", req.ID, normalize${S}(req.Payload))`;
  else if (v === 'update') body = `\trec := h.store.Get("${e}", req.ID)\n\tfor k, val := range normalize${S}(req.Payload) {\n\t\trec[k] = val\n\t}\n\th.store.Put("${e}", req.ID, rec)`;
  else if (v === 'delete') body = `\th.store.Delete("${e}", req.ID)`;
  else body = `\trec := h.store.Get("${e}", req.ID)\n\trec["archived"] = "${v === 'archive' ? 'true' : 'false'}"\n\trec["by"] = req.Actor\n\th.store.Put("${e}", req.ID, rec)`;
  const fieldDoc = fs.map(f => `\`${f}\``).join(', ');
  const src = `package handlers

import (
	"context"
	"fmt"
	"strings"
)

// ${S} ${{ create: 'creates a new', update: 'updates an existing', delete: 'deletes an existing', archive: 'archives an existing', restore: 'restores an archived' }[v]} ${e} record.
//
// It reads the ${fieldDoc} payload fields; every other field is ignored.
type ${S} struct{ store *Store }

// New${S} returns the ${e}.${v} handler bound to s.
func New${S}(s *Store) *${S} { return &${S}{store: s} }

// Name implements Handler.
func (h *${S}) Name() string { return "${e}.${v}" }

// validate checks the request shape. It is pure, so it never calls authorize.
func (h *${S}) validate(req Request) error {
	if req.ID <= 0 {
		return fmt.Errorf("%w: ${e} id %d", ErrInvalid, req.ID)
	}
${fs.map(f => `\tif v, ok := req.Payload["${f}"]; ok && len(v) > ${40 + i} {\n\t\treturn fmt.Errorf("%w: ${e} ${f} too long", ErrInvalid)\n\t}`).join('\n')}
	return nil
}

// normalize${S} trims and canonicalizes the payload fields this handler reads.
func normalize${S}(p map[string]string) map[string]string {
	out := map[string]string{}
${fs.map(f => `\tif v, ok := p["${f}"]; ok {\n\t\tout["${f}"] = ${f === 'status' ? 'strings.ToLower(strings.TrimSpace(v))' : 'strings.TrimSpace(v)'}\n\t}`).join('\n')}
	return out
}

// Preview implements Handler. Reading the preview needs ${e}.read.
func (h *${S}) Preview(ctx context.Context, req Request) (string, error) {
${authLine(e + '.read', '"", ')}	if err := h.validate(req); err != nil {
		return "", err
	}
	return fmt.Sprintf("${v} ${e} %d (%d fields)", req.ID, len(normalize${S}(req.Payload))), nil
}

// Handle implements Handler. The caller must hold ${e}.${v}; authorize runs
// before anything is validated or written.
func (h *${S}) Handle(ctx context.Context, req Request) error {
${noAuth ? '' : authLine(e + '.' + v, '')}	if err := h.validate(req); err != nil {
		return err
	}
${body}
	return nil
}
`;
  w(`handlers/handler_${e}_${v}.go`, src);
});
const g = spawnSync('gofmt', ['-w', out], { encoding: 'utf8' }); if (g.status !== 0) throw new Error('gofmt: ' + g.stderr);
