package inv

import (
	"fmt"
	"sort"
	"sync"
)

type store struct {
	mu    sync.Mutex
	cfg   Config
	seq   int
	items map[string]*Item
	skus  map[string]string // sku -> id
}

func newStore(cfg Config) *store {
	return &store{cfg: cfg, items: map[string]*Item{}, skus: map[string]string{}}
}

func (s *store) create(in itemInput) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.skus[in.SKU]; ok {
		return Item{}, errDuplicate
	}
	if s.cfg.limited() && len(s.items) >= s.cfg.MaxItems {
		return Item{}, errFull
	}
	s.seq++
	it := in.toItem(fmt.Sprintf("itm-%d", s.seq))
	s.items[it.ID] = &it
	s.skus[it.SKU] = it.ID
	return it, nil
}

func (s *store) get(id string) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return Item{}, errNotFound
	}
	return *it, nil
}

func (s *store) replace(id string, in itemInput) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.items[id]
	if !ok {
		return Item{}, errNotFound
	}
	if other, taken := s.skus[in.SKU]; taken && other != id {
		return Item{}, errDuplicate
	}
	delete(s.skus, cur.SKU)
	*cur = in.toItem(id)
	s.skus[cur.SKU] = id
	return *cur, nil
}

func (s *store) remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.items[id]
	if !ok {
		return errNotFound
	}
	delete(s.skus, cur.SKU)
	delete(s.items, id)
	return nil
}

func (s *store) adjust(id string, delta int) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.items[id]
	if !ok {
		return Item{}, errNotFound
	}
	if cur.Qty+delta < 0 {
		return Item{}, errNegative
	}
	cur.Qty += delta
	return *cur, nil
}

// list returns items with qty >= minQty sorted by sku; limit <= 0 means all.
func (s *store) list(minQty, limit int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Item, 0, len(s.items))
	for _, it := range s.items {
		if it.Qty >= minQty {
			out = append(out, *it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SKU < out[j].SKU })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
