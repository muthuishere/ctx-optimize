package handlers

import (
	"context"
	"fmt"
	"strings"
)

// ProjectDelete deletes an existing project record.
//
// It reads the `status`, `amount`, `priority` payload fields; every other field is ignored.
type ProjectDelete struct{ store *Store }

// NewProjectDelete returns the project.delete handler bound to s.
func NewProjectDelete(s *Store) *ProjectDelete { return &ProjectDelete{store: s} }

// Name implements Handler.
func (h *ProjectDelete) Name() string { return "project.delete" }

// validate checks the request shape. It is pure, so it never calls authorize.
func (h *ProjectDelete) validate(req Request) error {
	if req.ID <= 0 {
		return fmt.Errorf("%w: project id %d", ErrInvalid, req.ID)
	}
	if v, ok := req.Payload["status"]; ok && len(v) > 57 {
		return fmt.Errorf("%w: project status too long", ErrInvalid)
	}
	if v, ok := req.Payload["amount"]; ok && len(v) > 57 {
		return fmt.Errorf("%w: project amount too long", ErrInvalid)
	}
	if v, ok := req.Payload["priority"]; ok && len(v) > 57 {
		return fmt.Errorf("%w: project priority too long", ErrInvalid)
	}
	return nil
}

// normalizeProjectDelete trims and canonicalizes the payload fields this handler reads.
func normalizeProjectDelete(p map[string]string) map[string]string {
	out := map[string]string{}
	if v, ok := p["status"]; ok {
		out["status"] = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := p["amount"]; ok {
		out["amount"] = strings.TrimSpace(v)
	}
	if v, ok := p["priority"]; ok {
		out["priority"] = strings.TrimSpace(v)
	}
	return out
}

// Preview implements Handler. Reading the preview needs project.read.
func (h *ProjectDelete) Preview(ctx context.Context, req Request) (string, error) {
	if err := authorize(ctx, "project.read"); err != nil {
		return "", err
	}
	if err := h.validate(req); err != nil {
		return "", err
	}
	return fmt.Sprintf("delete project %d (%d fields)", req.ID, len(normalizeProjectDelete(req.Payload))), nil
}

// Handle implements Handler. The caller must hold project.delete; authorize runs
// before anything is validated or written.
func (h *ProjectDelete) Handle(ctx context.Context, req Request) error {
	if err := authorize(ctx, "project.delete"); err != nil {
		return err
	}
	if err := h.validate(req); err != nil {
		return err
	}
	h.store.Delete("project", req.ID)
	return nil
}
