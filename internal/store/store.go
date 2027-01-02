// Package store is the central, file-based artifact store — the "gathered
// world". One folder per module under the store root, everything plain,
// git-diffable text (ndjson/json), so the whole store can push/pull anywhere
// and a remote is never a query target: gather once, refresh cheaply, answer
// from the store.
//
// Layout per module key:
//
//	<root>/<key>/
//	  graph/nodes.ndjson   one schema.Node per line, sorted by id
//	  graph/edges.ndjson   one schema.Edge per line, sorted
//	  wiki/  cards/        (later stories)
//	  hooks/               dynamic adapters — travel with the store
//	  manifest.json        content hashes of every artifact
package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/schema"
)

// Root resolves the store root: flag > $CTX_OPTIMIZE_STORE > ~/ctxoptimize.
func Root(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	if env := os.Getenv("CTX_OPTIMIZE_STORE"); env != "" {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home: %w", err)
	}
	return filepath.Join(home, "ctxoptimize"), nil
}

// GrammarsDir resolves the machine-wide grammar-pack directory:
// $CTX_OPTIMIZE_GRAMMARS > ~/ctxoptimize/grammars. It lives here, beside Root,
// because BOTH the pack loader (internal/extract/code.LoadPacks) and the pack
// BUILDER (internal/grammar.Build) must agree on it — they disagreed before
// ADR 2026-07-25-structured-formats S6, so `grammar build` could write a pack
// where nothing would ever load it.
//
// Deliberately NOT routed through Root: grammars answer to their own env var,
// not $CTX_OPTIMIZE_STORE (unlike the manifest/route pack dirs, which do go
// through Root). Unifying those is a behavior change, not this fix.
func GrammarsDir() (string, error) {
	if env := os.Getenv("CTX_OPTIMIZE_GRAMMARS"); env != "" {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home: %w", err)
	}
	return filepath.Join(home, "ctxoptimize", "grammars"), nil
}

// ModuleKey derives the store key from a module path: the repo's basename, so
// the layout reads ~/ctxoptimize/<repo-name>/. Custom module names come from
// ctx-optimize.json's "name" field (resolved by the caller), which also
// disambiguates two repos sharing a basename.
func ModuleKey(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	key := sanitizeKey(filepath.Base(abs))
	if key == "" {
		return "", fmt.Errorf("empty module key for %s", path)
	}
	return key, nil
}

// SanitizeKey keeps a module name filesystem- and URL-safe — callers pass
// user-chosen names (ctx-optimize.json "name") through it.
func SanitizeKey(name string) string { return sanitizeKey(name) }

// SanitizeKeyPath sanitizes a multi-module store key while PRESERVING the
// path structure: "<rootKey>/<repo-relative-module-path>" mirrors the repo
// tree under the store root. Each segment is sanitized independently; empty
// segments collapse.
func SanitizeKeyPath(key string) string {
	parts := strings.Split(strings.Trim(key, "/"), "/")
	out := parts[:0]
	for _, p := range parts {
		if s := sanitizeKey(p); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "/")
}

// sanitizeKey keeps a name filesystem- and URL-safe.
func sanitizeKey(name string) string {
	var sb strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			sb.WriteRune(r)
		default:
			sb.WriteByte('-')
		}
	}
	return strings.Trim(sb.String(), "-.")
}

// Store is one module's folder. Open creates the layout if absent (init is
// just Open — pointing at a folder IS the database, no ceremony).
type Store struct {
	Dir string
	// held: this value was handed out by Locked and owns the write lock.
	held bool
}

// Handle returns the Store for root/key WITHOUT creating anything: for read
// verbs, which must never leave a directory behind. Every reader of a Store
// treats a missing directory as an empty store.
func Handle(root, key string) *Store { return &Store{Dir: filepath.Join(root, key)} }

func Open(root, key string) (*Store, error) {
	dir := filepath.Join(root, key)
	for _, sub := range []string{"graph", "wiki", "cards", "hooks"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create store layout: %w", err)
		}
	}
	// Mark the store as being worked on, so the size-limit cleaner leaves it
	// alone for ten minutes while a gather runs (a new store has no such file).
	now := time.Now()
	_ = os.Chtimes(filepath.Join(dir, "source.json"), now, now)
	return &Store{Dir: dir}, nil
}

// ---- graph persistence ----

func (s *Store) nodesPath() string { return filepath.Join(s.Dir, "graph", "nodes.ndjson") }
func (s *Store) edgesPath() string { return filepath.Join(s.Dir, "graph", "edges.ndjson") }

// Nodes loads all nodes (empty store → empty slice, not an error).
func (s *Store) Nodes() ([]schema.Node, error) {
	return parseNDJSONParallel[schema.Node](s.nodesPath())
}

// ReadNodes loads all nodes with only the fields T has.
func ReadNodes[T any](s *Store) ([]T, error) { return parseNDJSONParallel[T](s.nodesPath()) }

// NodesHash names the content of the node file, as recorded with the index.
func (s *Store) NodesHash() (string, bool) {
	c, ok := readContentStamp(s.nodesPath())
	return c.Hash, ok
}

// Edges loads all edges.
func (s *Store) Edges() ([]schema.Edge, error) {
	return parseNDJSONParallel[schema.Edge](s.edgesPath())
}

// parseNDJSONParallel decodes an ndjson file across all cores while keeping
// line order (results stay deterministic). Kernel-scale stores (275k nodes)
// decode in ~1/6 the single-threaded time on a big desktop.
func parseNDJSONParallel[T any](path string) ([]T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var lines [][]byte
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		var line []byte
		if i < 0 {
			line, data = data, nil
		} else {
			line, data = data[:i], data[i+1:]
		}
		if len(bytes.TrimSpace(line)) > 0 {
			lines = append(lines, line)
		}
	}
	out := make([]T, len(lines))
	workers := runtime.GOMAXPROCS(0) // container-aware; NumCPU ignores cgroup quotas
	if workers > len(lines) {
		workers = len(lines)
	}
	if workers < 1 {
		return out, nil
	}
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	chunk := (len(lines) + workers - 1) / workers
	for w := 0; w < workers; w++ {
		lo := w * chunk
		hi := min(lo+chunk, len(lines))
		if lo >= hi {
			break
		}
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			for i := lo; i < hi; i++ {
				if err := json.Unmarshal(lines[i], &out[i]); err != nil {
					select {
					case errCh <- fmt.Errorf("%s line %d: %w", filepath.Base(path), i+1, err):
					default:
					}
					return
				}
			}
		}(lo, hi)
	}
	wg.Wait()
	select {
	case err := <-errCh:
		return nil, err
	default:
	}
	return out, nil
}

// Merge upserts a validated batch into the graph: nodes replace by id (a
// producer re-emitting a node updates it), edges dedupe by
// (source,target,relation). Files are rewritten sorted so diffs stay stable —
// git-clean is a feature, not an accident.
func (s *Store) Merge(b *schema.Batch) (nodesAdded, edgesAdded int, err error) {
	err = s.Locked(func(s *Store) error {
		nodesAdded, edgesAdded, err = s.merge(b)
		return err
	})
	return nodesAdded, edgesAdded, err
}

func (s *Store) merge(b *schema.Batch) (nodesAdded, edgesAdded int, err error) {
	if err := b.Validate(); err != nil {
		return 0, 0, fmt.Errorf("reject batch: %w", err)
	}
	existing, err := s.Nodes()
	if err != nil {
		return 0, 0, err
	}
	byID := make(map[string]schema.Node, len(existing)+len(b.Nodes))
	for _, n := range existing {
		byID[n.ID] = n
	}
	for _, n := range b.Nodes {
		if n.Metadata == nil {
			n.Metadata = map[string]string{}
		}
		// Stamp provenance only when absent: `merge` re-feeds stored nodes
		// and must not overwrite their original producer.
		if n.Metadata["producer"] == "" {
			n.Metadata["producer"] = b.Producer
		}
		if old, ok := byID[n.ID]; !ok {
			nodesAdded++
		} else if op := old.Metadata["producer"]; op != "" {
			// Upserting an existing node never re-owns it — otherwise a
			// later Replace by the upserter would prune the original
			// producer's artifact.
			n.Metadata["producer"] = op
		}
		byID[n.ID] = n
	}
	nodes := mergeOrdered(existing, byID, nodeKey)

	oldEdges, err := s.Edges()
	if err != nil {
		return 0, 0, err
	}
	edgeKey := func(e schema.Edge) string { return e.Source + "\x00" + e.Target + "\x00" + e.Relation }
	byKey := make(map[string]schema.Edge, len(oldEdges)+len(b.Edges))
	for _, e := range oldEdges {
		byKey[edgeKey(e)] = e
	}
	for _, e := range b.Edges {
		if e.Metadata == nil {
			e.Metadata = map[string]string{}
		}
		if e.Metadata["producer"] == "" {
			e.Metadata["producer"] = b.Producer
		}
		if old, ok := byKey[edgeKey(e)]; !ok {
			edgesAdded++
		} else if op := old.Metadata["producer"]; op != "" {
			e.Metadata["producer"] = op
		}
		byKey[edgeKey(e)] = e
	}
	edges := mergeOrdered(oldEdges, byKey, edgeKeyOf)

	if err := s.writeGraph(nodes, edges); err != nil {
		return 0, 0, err
	}
	return nodesAdded, edgesAdded, nil
}

// ReplaceResult is one batch's outcome inside ReplaceAll. Err is per-producer
// on purpose: one producer tripping the shrink guard must not stop the others
// from landing, which is the containment the caller already relied on when it
// looped over Replace.
type ReplaceResult struct {
	Producer string
	Added    int
	Pruned   int
	Err      error
}

// ReplaceAll applies every batch in ONE read-merge-write cycle.
//
// Replace is producer-scoped, so committing N producers used to mean N full
// passes over the graph: N reads of nodes.ndjson + edges.ndjson, N sorts of
// every node and edge, N whole-file writes. The work grows in the wrong
// variable — adding a producer re-reads and rewrites everything the others
// already wrote. Profiled on java-spring (~200k nodes), store.Replace was 3.86s
// of a 7.5s gather, and simply ADDING the boundaries producer cost +0.8s of
// pure re-read/re-write for ~400 new ports.
//
// The semantics are identical to calling Replace in a loop, deliberately so:
// batches are applied IN ORDER against the running state, each pruning only
// its own producer's artifacts, so a later batch sees an earlier one's nodes
// exactly as it would have on disk. Output bytes are unchanged.
func (s *Store) ReplaceAll(batches []*schema.Batch, force bool) (results []ReplaceResult, err error) {
	err = s.Locked(func(s *Store) error {
		results, err = s.replaceAll(batches, force)
		return err
	})
	return results, err
}

func (s *Store) replaceAll(batches []*schema.Batch, force bool) ([]ReplaceResult, error) {
	var nodes []schema.Node
	var oldEdges []schema.Edge
	var nerr, eerr error
	checked := make([]checkedBatch, len(batches))
	var wg sync.WaitGroup
	wg.Add(2 + len(batches))
	go func() { defer wg.Done(); nodes, nerr = s.Nodes() }()
	go func() { defer wg.Done(); oldEdges, eerr = s.Edges() }()
	for i, b := range batches {
		go func() { defer wg.Done(); checked[i] = checkBatch(b) }()
	}
	wg.Wait()
	if nerr != nil {
		return nil, nerr
	}
	if eerr != nil {
		return nil, eerr
	}
	for _, c := range checked { // in batch order, whatever finished first
		if c.note != "" {
			fmt.Fprint(os.Stderr, c.note)
		}
	}
	if results, ok, err := s.replaceAllMerge(nodes, oldEdges, checked, force); ok {
		return results, err
	}
	return s.replaceAllMaps(nodes, oldEdges, checked, force)
}

// checkedBatch is one batch after the schema door: what is accepted, or why the
// whole batch is refused.
type checkedBatch struct {
	batch    *schema.Batch
	accepted *schema.Batch
	err      error
	note     string
}

func checkBatch(b *schema.Batch) checkedBatch {
	c := checkedBatch{batch: b}
	accepted, quarantined, verr := b.PartitionValidate(nil)
	if verr != nil {
		c.err = fmt.Errorf("reject batch: %w", verr)
		return c
	}
	nodeDrops := len(b.Nodes) - len(accepted.Nodes)
	if total := len(b.Nodes); total > 0 && float64(nodeDrops)/float64(total) > 0.05 {
		c.err = fmt.Errorf("reject batch: %d/%d nodes invalid (>5%%) — producer likely broken; first: %q (%s)", nodeDrops, total, quarantined[0].ID, quarantined[0].Reason)
		return c
	}
	if len(quarantined) > 0 {
		c.note = fmt.Sprintf("ctx-optimize: quarantined %d invalid item(s), committing %d valid nodes (e.g. %q: %s)\n", len(quarantined), len(accepted.Nodes), quarantined[0].ID, quarantined[0].Reason)
	}
	c.accepted = accepted
	return c
}

// replaceAllMaps is the plain statement of what ReplaceAll means, and the
// fallback for stores the ordered merge will not vouch for.
func (s *Store) replaceAllMaps(nodes []schema.Node, oldEdges []schema.Edge, checked []checkedBatch, force bool) ([]ReplaceResult, error) {
	byID := make(map[string]schema.Node, len(nodes))
	prevIDs := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
		prevIDs[n.ID] = true
	}
	byKey := make(map[string]schema.Edge, len(oldEdges))
	for _, e := range oldEdges {
		byKey[edgeMergeKey(e)] = e
	}

	results := make([]ReplaceResult, 0, len(checked))
	changed := false
	for _, c := range checked {
		b := c.batch
		res := ReplaceResult{Producer: b.Producer}
		if c.err != nil {
			res.Err = c.err
			results = append(results, res)
			continue
		}
		acc := c.accepted

		prev := 0
		for _, n := range byID {
			if n.Metadata["producer"] == b.Producer {
				prev++
			}
		}
		if prev > 0 && len(acc.Nodes)*2 < prev && !force {
			res.Err = fmt.Errorf("refusing to shrink producer %q from %d to %d nodes — pass --force if this is a real deletion", b.Producer, prev, len(acc.Nodes))
			results = append(results, res)
			continue
		}

		newIDs := make(map[string]bool, len(acc.Nodes))
		for _, n := range acc.Nodes {
			newIDs[n.ID] = true
		}
		// This producer's previous artifacts leave: the ones it no longer emits
		// are pruned, the ones it re-emits are restated below with fresh content.
		for id, n := range byID {
			if n.Metadata["producer"] != b.Producer {
				continue
			}
			if !newIDs[id] {
				res.Pruned++
			}
			delete(byID, id)
		}
		for _, n := range acc.Nodes {
			if n.Metadata == nil {
				n.Metadata = map[string]string{}
			}
			if n.Metadata["producer"] == "" {
				n.Metadata["producer"] = b.Producer
			}
			if !prevIDs[n.ID] {
				res.Added++
			}
			byID[n.ID] = n
		}
		for _, n := range acc.Nodes {
			prevIDs[n.ID] = true
		}

		for k, e := range byKey {
			if e.Metadata["producer"] == b.Producer {
				delete(byKey, k) // fully re-stated by the batch
			}
		}
		for _, e := range acc.Edges {
			if e.Metadata == nil {
				e.Metadata = map[string]string{}
			}
			if e.Metadata["producer"] == "" {
				e.Metadata["producer"] = b.Producer
			}
			byKey[edgeMergeKey(e)] = e
		}
		changed = true
		results = append(results, res)
	}
	if !changed {
		return results, nil
	}

	// Order by MERGE, not by sort: both slices came off disk already sorted, so
	// the survivors keep their order and only genuinely new keys need sorting.
	// Measured on go-kubernetes this was 59% of the whole store phase.
	out := mergeOrdered(nodes, byID, nodeKey)
	edges := mergeOrdered(oldEdges, byKey, edgeKeyOf)

	if err := s.writeGraph(out, edges); err != nil {
		return nil, err // nothing landed, so no batch has a result
	}
	return results, nil
}

// edgeMergeKey identifies an edge for replacement/dedup. Shared by Replace and
// ReplaceAll so the two can never disagree about what "the same edge" means.
func edgeMergeKey(e schema.Edge) string {
	return e.Source + "\x00" + e.Target + "\x00" + e.Relation
}

// Replace is producer-scoped replacement: the batch becomes the producer's
// ENTIRE truth — nodes/edges previously from this producer that it no longer
// emits are pruned (files deleted from the repo leave the graph). Other
// producers' artifacts are untouched. Shrink guard (graphify-proven): a
// re-gather emitting less than half the producer's previous nodes is more
// likely a broken run than a huge refactor — refuse unless forced.
//
// Prefer ReplaceAll when committing several producers at once — this does a
// full read+sort+write per call.
func (s *Store) Replace(b *schema.Batch, force bool) (added, pruned int, err error) {
	err = s.Locked(func(s *Store) error {
		added, pruned, err = s.replace(b, force)
		return err
	})
	return added, pruned, err
}

func (s *Store) replace(b *schema.Batch, force bool) (added, pruned int, err error) {
	existing, err := s.Nodes()
	if err != nil {
		return 0, 0, err
	}
	// SPIKE (ADR 2026-07-24-scale-robust-gather): partition instead of
	// reject-whole. Invalid nodes are quarantined, the valid remainder committed;
	// edges are cascade-dropped ONLY when an endpoint was quarantined this batch
	// (cross-batch/forward edges to absent nodes stay — original Validate allowed
	// them). The abort guard keys off NODE drops (a broken producer emits bad
	// nodes wholesale), not edge drops.
	accepted, quarantined, verr := b.PartitionValidate(nil)
	if verr != nil {
		return 0, 0, fmt.Errorf("reject batch: %w", verr)
	}
	nodeDrops := len(b.Nodes) - len(accepted.Nodes)
	if total := len(b.Nodes); total > 0 && float64(nodeDrops)/float64(total) > 0.05 {
		return 0, 0, fmt.Errorf("reject batch: %d/%d nodes invalid (>5%%) — producer likely broken; first: %q (%s)", nodeDrops, total, quarantined[0].ID, quarantined[0].Reason)
	}
	if len(quarantined) > 0 {
		fmt.Fprintf(os.Stderr, "ctx-optimize: quarantined %d invalid item(s), committing %d valid nodes (e.g. %q: %s)\n", len(quarantined), len(accepted.Nodes), quarantined[0].ID, quarantined[0].Reason)
	}
	b = accepted
	prev := 0
	for _, n := range existing {
		if n.Metadata["producer"] == b.Producer {
			prev++
		}
	}
	if prev > 0 && len(b.Nodes)*2 < prev && !force {
		return 0, 0, fmt.Errorf("refusing to shrink producer %q from %d to %d nodes — pass --force if this is a real deletion", b.Producer, prev, len(b.Nodes))
	}

	newIDs := map[string]bool{}
	for _, n := range b.Nodes {
		newIDs[n.ID] = true
	}
	prevIDs := make(map[string]bool, len(existing))
	// NOT existing[:0]: the merge below needs the on-disk order intact, and
	// aliasing the backing array would overwrite it as we filter.
	kept := make([]schema.Node, 0, len(existing))
	for _, n := range existing {
		prevIDs[n.ID] = true
		if n.Metadata["producer"] == b.Producer && !newIDs[n.ID] {
			pruned++
			continue
		}
		if n.Metadata["producer"] == b.Producer {
			continue // re-emitted below with fresh content
		}
		kept = append(kept, n)
	}
	byID := make(map[string]schema.Node, len(kept)+len(b.Nodes))
	for _, n := range kept {
		byID[n.ID] = n
	}
	for _, n := range b.Nodes {
		if n.Metadata == nil {
			n.Metadata = map[string]string{}
		}
		if n.Metadata["producer"] == "" {
			n.Metadata["producer"] = b.Producer
		}
		if !prevIDs[n.ID] {
			added++
		}
		byID[n.ID] = n
	}
	nodes := mergeOrdered(existing, byID, nodeKey)

	oldEdges, err := s.Edges()
	if err != nil {
		return 0, 0, err
	}
	edgeKey := func(e schema.Edge) string { return e.Source + "\x00" + e.Target + "\x00" + e.Relation }
	byKey := map[string]schema.Edge{}
	for _, e := range oldEdges {
		if e.Metadata["producer"] == b.Producer {
			continue // this producer's edges are fully re-stated by the batch
		}
		byKey[edgeKey(e)] = e
	}
	for _, e := range b.Edges {
		if e.Metadata == nil {
			e.Metadata = map[string]string{}
		}
		if e.Metadata["producer"] == "" {
			e.Metadata["producer"] = b.Producer
		}
		byKey[edgeKey(e)] = e
	}
	edges := mergeOrdered(oldEdges, byKey, edgeKeyOf)

	if err := s.writeGraph(nodes, edges); err != nil {
		return 0, 0, err
	}
	return added, pruned, nil
}

// ---- manifest ----

// Entry is one artifact's fingerprint. Sync and refresh both key on Hash —
// mtime/size are only a fast-path gate, content hash is the truth.
type Entry struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

type Manifest struct {
	Files map[string]Entry `json:"files"` // store-relative path → entry
}

func (s *Store) manifestPath() string { return filepath.Join(s.Dir, "manifest.json") }

// UpdateManifest re-fingerprints every artifact file and writes manifest.json.
// The manifest itself and config are excluded (config may hold a remote URL
// that differs per machine; the manifest can't contain its own hash).
// Mirrored multi-module layouts can NEST one store inside another (a maven
// module under src/main/resources of its parent, say) — a descendant dir
// that is itself a store is skipped: it owns its own manifest, and walking
// it here both lies about this store's content and races a concurrent
// gather's atomic renames.
func (s *Store) UpdateManifest() (m *Manifest, err error) {
	err = s.Locked(func(s *Store) error {
		m, err = s.updateManifest()
		return err
	})
	return m, err
}

func (s *Store) updateManifest() (*Manifest, error) {
	m := &Manifest{Files: map[string]Entry{}}
	err := filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == s.Dir {
				return nil
			}
			if _, err := os.Stat(filepath.Join(path, "graph")); err == nil {
				return filepath.SkipDir // nested module store
			}
			if _, err := os.Stat(filepath.Join(path, "manifest.json")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(s.Dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "manifest.json" || rel == "config.json" || rel == "source.json" || rel == "sources.json" || strings.HasSuffix(rel, ".tmp") {
			return nil // machine-local (config/source/sources freshness) or transient (.tmp) — never fingerprinted
		}
		// graph/index/ is machine-local AND large (432MB on linux). Two reasons
		// it is never fingerprinted: its header embeds the source file's
		// size+mtime so the manifest would never be stable, and hashing it on
		// every gather is exactly the recurring tax the wiki charged before
		// 0.12.0 (~1.1s/gather for an artifact nothing reads). It stores byte
		// offsets into this machine's graph, is rebuilt on demand, and does not
		// travel (ADR 2026-08-05-query-at-scale).
		if strings.HasPrefix(rel, "graph/index/") {
			return fs.SkipDir
		}
		h, size, err := hashFile(path)
		if os.IsNotExist(err) {
			return nil // transient tmp renamed away mid-walk
		}
		if err != nil {
			return err
		}
		m.Files[rel] = Entry{Hash: h, Size: size}
		return nil
	})
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return m, writeFile(s.manifestPath(), append(data, '\n'))
}

// Manifest loads the current manifest (absent → empty).
func (s *Store) Manifest() (*Manifest, error) {
	data, err := os.ReadFile(s.manifestPath())
	if os.IsNotExist(err) {
		return &Manifest{Files: map[string]Entry{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if m.Files == nil {
		m.Files = map[string]Entry{}
	}
	return &m, nil
}

// ---- source provenance (freshness) ----
//
// source.json records, per gathered root, the git HEAD captured at add time.
// It is source provenance (a different axis from the content-hash manifest,
// which fingerprints store artifacts for sync) and drives the freshness signal.

func (s *Store) sourcePath() string { return filepath.Join(s.Dir, "source.json") }

// Sources returns recorded source provenance (absent → empty, never an error).
func (s *Store) Sources() ([]freshness.Source, error) {
	data, err := os.ReadFile(s.sourcePath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var srcs []freshness.Source
	if err := json.Unmarshal(data, &srcs); err != nil {
		return nil, fmt.Errorf("parse source.json: %w", err)
	}
	return srcs, nil
}

// RecordSource upserts one root's provenance keyed by absolute path, then
// rewrites source.json sorted by path so diffs stay stable.
func (s *Store) RecordSource(src freshness.Source) error {
	return s.Locked(func(s *Store) error { return s.recordSource(src) })
}

func (s *Store) recordSource(src freshness.Source) error {
	srcs, err := s.Sources()
	if err != nil {
		return err
	}
	replaced := false
	for i := range srcs {
		if srcs[i].Path == src.Path {
			srcs[i] = src
			replaced = true
		} else {
			// The graph now holds src, so a tree gathered here before must not
			// pass for unchanged.
			srcs[i].TreeSig = ""
		}
	}
	if !replaced {
		srcs = append(srcs, src)
	}
	sort.Slice(srcs, func(i, j int) bool { return srcs[i].Path < srcs[j].Path })
	data, err := json.MarshalIndent(srcs, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(s.sourcePath(), append(data, '\n'))
}

// PruneSources drops recorded sources for which keep returns false and
// rewrites source.json only when something was dropped. A gather uses it to
// forget records another checkout left in this store (ADR 2026-11-29 A2).
func (s *Store) PruneSources(keep func(path string) bool) error {
	return s.Locked(func(s *Store) error { return s.pruneSources(keep) })
}

func (s *Store) pruneSources(keep func(path string) bool) error {
	srcs, err := s.Sources()
	if err != nil {
		return err
	}
	kept := srcs[:0:0]
	for _, src := range srcs {
		if keep(src.Path) {
			kept = append(kept, src)
		}
	}
	if len(kept) == len(srcs) {
		return nil
	}
	data, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(s.sourcePath(), append(data, '\n'))
}

// ---- helpers ----

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func readNDJSON(path string, each func([]byte) error) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<24) // long lines: big doc-comment metadata
	for sc.Scan() {
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		if err := each(line); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return sc.Err()
}

// createTemp opens a UNIQUELY named temp file beside path, for the
// write-then-rename swap every store artifact uses.
//
// It used to be a fixed "<path>.tmp", which is only atomic against readers —
// never against a second writer. Two gathers on one store then truncated each
// other's temp, the first rename consumed it, and the loser failed with
// ENOENT, aborting its lane and leaving a partial store. Observed on a linux
// v6.9 gather (2026-08-13): `commit code: rename …/nodes.ndjson.tmp →
// nodes.ndjson: no such file or directory`, which cost the manifest, the
// source record and the lookup index in one shot. A unique name per writer
// makes each rename its own; last writer wins, and neither store is torn.
func createTemp(path string) (*os.File, error) {
	return os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
}

// staged is a finished temp file waiting to be renamed over a graph file.
type staged struct{ tmp, path, hash string }

// stageNDJSON writes records to a temp file beside path, hashing them on the
// way. The hash is taken from the same bytes on their way to disk, so it costs
// one pass over an already-hot buffer and no extra read; it is what lets the
// lookup index tell "rewritten" from "changed" (ADR 18) — a gather that produced
// identical bytes must not invalidate the index.
func stageNDJSON(path string, n int, item func(int) any) (staged, error) {
	f, err := createTemp(path)
	if err != nil {
		return staged{}, err
	}
	tmp := f.Name()
	h := sha256.New()
	w := bufio.NewWriter(io.MultiWriter(f, h))
	enc := json.NewEncoder(w)
	for i := 0; i < n && err == nil; i++ {
		err = enc.Encode(item(i))
	}
	if err == nil {
		err = w.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp) // a failed write must not leave the temp behind
		return staged{}, err
	}
	return staged{tmp, path, hex.EncodeToString(h.Sum(nil))}, nil
}

// writeGraph writes both graph files before it renames either, so a write that
// fails (a full disk) leaves the old graph whole.
func (s *Store) writeGraph(nodes []schema.Node, edges []schema.Edge) error {
	n, err := stageNDJSON(s.nodesPath(), len(nodes), func(i int) any { return nodes[i] })
	if err != nil {
		return s.keptOld(err)
	}
	e, err := stageNDJSON(s.edgesPath(), len(edges), func(i int) any { return edges[i] })
	if err != nil {
		os.Remove(n.tmp)
		return s.keptOld(err)
	}
	return swapBoth(n, e)
}

func (s *Store) keptOld(err error) error {
	return fmt.Errorf("could not write the graph of %s, the old graph is unchanged: %w", s.Dir, err)
}

func swapBoth(n, e staged) error {
	if err := swapIn(n); err != nil {
		os.Remove(e.tmp)
		return err
	}
	return swapIn(e)
}

// swapIn renames a finished temp file over path and stamps it with the hash of
// its content.
func swapIn(f staged) error {
	tmp, path, hash := f.tmp, f.path, f.hash
	// Stat the TEMP inode, before the rename. rename(2) carries the inode's
	// size+mtime across, so this describes exactly the bytes we hashed — while
	// stat-ing the destination after the rename could pick up a concurrent
	// writer's file and pair its mtime with our hash, which is the one way a
	// sidecar could ever validate a lie.
	st, serr := os.Stat(tmp)
	if err := rename(tmp, path); err != nil { // atomic swap: readers never see a half-written graph
		os.Remove(tmp)
		return err
	}
	if serr == nil {
		// Best-effort: no stamp means the index reads as stale and lookups fall
		// back to the full scan. Slower, never wrong — so it must not fail a
		// gather that has already landed. It lands under graph/index/, which is
		// machine-local and excluded from the manifest, so the store's
		// transported artifact set is byte-for-byte what it was.
		_ = writeContentStamp(path, contentStamp{
			Size: st.Size(), MTime: st.ModTime().UnixNano(), Hash: hash,
		})
	}
	return nil
}
