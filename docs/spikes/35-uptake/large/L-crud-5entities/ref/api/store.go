package api

import (
	"strconv"
	"sync"
)

// store is a concurrency-safe in-memory collection with sequential string ids.
// Ids are never reused after a delete.
type store[T any] struct {
	mu    sync.Mutex
	next  int
	order []string
	items map[string]T
}

func newStore[T any]() *store[T] {
	return &store[T]{next: 1, items: map[string]T{}}
}

// add creates an item; build receives the new id and returns the value to store.
func (s *store[T]) add(build func(id string) T) T {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strconv.Itoa(s.next)
	s.next++
	v := build(id)
	s.items[id] = v
	s.order = append(s.order, id)
	return v
}

func (s *store[T]) get(id string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[id]
	return v, ok
}

func (s *store[T]) put(id string, v T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[id] = v
}

func (s *store[T]) del(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return false
	}
	delete(s.items, id)
	for i, o := range s.order {
		if o == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	return true
}

// all returns the items in creation order; never nil.
func (s *store[T]) all() []T {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]T, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.items[id])
	}
	return out
}
