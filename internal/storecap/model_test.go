package storecap

// Model 1: the disk-limit cleanup. The model is written from the documented
// rules (package comment, places.go, ADR 2027-01-01-one-disk-limit), not from
// the code; Conform drives the real MakePlan and Apply through every step and
// compares which files survive. Bounded: every state of this small world.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/modelcheck"
)

// The things that may be cleaned. Their order here is the documented deletion
// order of their kinds; a and b are stores (b may be an orphaned worktree's).
const (
	iTemp = iota
	iOutput
	iTool
	iPart
	iA
	iB
	nItems
)

var itemName = [nItems]string{"temp", "output", "tool", "logpart", "storeA", "storeB"}

const (
	gone = iota
	m5
	m15
	h23
	h25
	d1
	d2
	d3
	d6
	d8
)

var ages = [...]time.Duration{gone: 0, m5: 5 * time.Minute, m15: 15 * time.Minute, h23: 23 * hour, h25: 25 * hour,
	d1: 24 * hour, d2: 48 * hour, d3: 72 * hour, d6: 6 * 24 * hour, d8: 8 * 24 * hour}

const unitSize = 64 * kb

var itemUnits = [nItems]int{1, 1, 1, 1, 2, 2}

type world struct {
	Age    [nItems]uint8 // gone, or how long ago it was last written
	Orphan bool          // b belongs to a deleted worktree
	Room   uint8         // the limit: room for this many units besides what is never deleted
	Plan   [nItems]uint8 // item+1 in deletion order
	Phase  uint8         // 0 start, 1 planned, 2 planned and something happened, 3 applied
	Lost   string        // the never-delete file that went missing
}

type act struct {
	Do   string
	Item int
}

// rules is the documented behaviour.
type rules struct{ writeToLogPart bool }

func (r rules) size(w world) int { // in units, above what is never deleted
	n := 0
	for i := range nItems {
		if w.Age[i] == gone || (i == iTool || i == iTemp) && ages[w.Age[i]] < Recent {
			continue // in use and written again anyway: not counted
		}
		n += itemUnits[i]
	}
	return n
}

func eligible(i int, age time.Duration) bool {
	switch i {
	case iTemp:
		return age >= 24*hour
	case iPart:
		return age >= 7*24*hour
	}
	return age >= Recent
}

func (r rules) plan(w world) (p [nItems]uint8) {
	over := func(w world) bool { return r.size(w) > int(w.Room) }
	if !over(w) {
		return p
	}
	var order []int
	for i := range iA {
		order = append(order, i)
	}
	stores := []int{iA, iB}
	slices.SortStableFunc(stores, func(x, y int) int { // orphans first, then the least recently used
		ox, oy := w.Orphan && x == iB, w.Orphan && y == iB
		if ox != oy {
			if ox {
				return -1
			}
			return 1
		}
		return int(ages[w.Age[y]] - ages[w.Age[x]])
	})
	n := 0
	for _, i := range append(order, stores...) {
		if w.Age[i] == gone || !eligible(i, ages[w.Age[i]]) {
			continue
		}
		p[n] = uint8(i + 1)
		n++
		w.Age[i] = gone // deleting stops as soon as what is left is under the limit
		if !over(w) {
			break
		}
	}
	return p
}

func apply(w world, p [nItems]uint8) world {
	for _, x := range p {
		if x == 0 {
			break
		}
		i := int(x - 1)
		if w.Age[i] != gone && ages[w.Age[i]] >= Recent {
			w.Age[i] = gone
		}
	}
	return w
}

func (r rules) step(w world, a act) (world, bool) {
	switch a.Do {
	case "plan":
		w.Plan, w.Phase = r.plan(w), 1
	case "write": // a write arrives between the plan and the delete
		if w.Age[a.Item] == gone || a.Item == iPart && !r.writeToLogPart {
			return w, false
		}
		w.Age[a.Item], w.Phase = m5, 2
	case "second cleaner": // plans and deletes while the first holds its plan
		w = apply(w, r.plan(w))
		w.Phase = 2
	case "apply":
		w = apply(w, w.Plan)
		w.Phase = 3
	}
	return w, true
}

func (r rules) model(inits []world) modelcheck.Model[world, act] {
	return modelcheck.Model[world, act]{
		Init: inits,
		Actions: func(w world) []act {
			switch w.Phase {
			case 0:
				return []act{{Do: "plan"}}
			case 1:
				as := []act{{Do: "apply"}, {Do: "second cleaner"}}
				for i := range nItems {
					as = append(as, act{"write", i})
				}
				return as
			case 2:
				return []act{{Do: "apply"}}
			}
			return nil
		},
		Step: r.step,
		// The never-delete rules, said again as checks on each step.
		Check: func(before world, a act, after world) string {
			if after.Lost != "" {
				return "a never-delete file is gone"
			}
			for i := range nItems {
				if before.Age[i] != gone && after.Age[i] == gone && !eligible(i, ages[before.Age[i]]) {
					return "deleted something too new: " + itemName[i]
				}
			}
			if a.Do == "plan" {
				last := -1
				for _, x := range after.Plan {
					if x != 0 {
						last = int(x - 1)
					}
				}
				if last >= 0 { // without the last item it must still be over
					w := after
					for _, x := range after.Plan {
						if x != 0 && int(x-1) != last {
							w.Age[x-1] = gone
						}
					}
					if r.size(w) <= int(w.Room) {
						return "deletes more than it takes to get under the limit"
					}
				}
			}
			return ""
		},
	}
}

func worlds() (out []world) {
	pick := func(i int) []uint8 {
		return [][]uint8{iTemp: {h23, h25}, iOutput: {m5, m15}, iTool: {m5, m15}, iPart: {d6, d8}, iA: {m5, d2}, iB: {d1, d3}}[i]
	}
	for bits := range 1 << nItems {
		for _, orphan := range []bool{false, true} {
			for _, room := range []uint8{0, 3, 6} {
				w := world{Orphan: orphan, Room: room}
				for i := range nItems {
					w.Age[i] = pick(i)[bits>>i&1]
				}
				out = append(out, w)
			}
		}
	}
	return out
}

// rig is the real thing: one folder tree, rebuilt for every replay.
type rig struct {
	t         *testing.T
	base      string
	now       time.Time
	w         world // what the test itself did (ages, phase); survival is read from disk
	plan      *Plan
	in        Input
	items     [nItems][]string // the files of each item
	keep      []string
	noSymlink bool
}

var neverDeleted = []string{"root/config.json", "root/profiles.yaml", "root/audit.ndjson", "root/.tokens/t",
	"root/grammars/mine.wasm", "root/teamdata/repos.json", "root/teamdata/live/graph/nodes.ndjson",
	"root/r/graph/nodes.ndjson", "root/packs/graph/nodes.ndjson", "root/notes.txt", "root/mine/readme", "outside/victim", "ctx-grammar-mine/x"}

func (r *rig) path(rel string) string { return filepath.Join(r.base, filepath.FromSlash(rel)) }

// stamp sets a file, and every folder between it and the base, to an age.
func (r *rig) stamp(p string, age time.Duration) {
	at := r.now.Add(-age)
	for ; len(p) > len(r.base); p = filepath.Dir(p) {
		if err := os.Chtimes(p, at, at); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *rig) write(rel string, size int) string {
	p := r.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *rig) Reset(w world) error {
	r.build(w)
	return nil
}

func (r *rig) build(w world) {
	if err := os.RemoveAll(r.base); err != nil {
		r.t.Fatal(err)
	}
	r.w, r.plan = w, nil
	files := [nItems][]string{
		{"root/artifacts/.tmp-7"},
		{"root/artifacts/out.txt"},
		{"root/toolchain/zig-x/zig"},
		{"root/compress-1700000000.ndjson.gz"},
		{"root/a/graph/nodes.ndjson", "root/a/source.json"},
		{"root/b/graph/nodes.ndjson", "root/b/source.json"},
	}
	fixed, kept := 0, []string{}
	for _, rel := range neverDeleted {
		kept = append(kept, r.write(rel, 100))
		if filepath.Dir(rel) != "outside" && rel != "ctx-grammar-mine/x" {
			fixed += 100
		}
	}
	for i := range nItems {
		r.items[i] = nil
		size := itemUnits[i] * unitSize
		for k, rel := range files[i] {
			n := size - 16
			if len(files[i]) == 1 {
				n = size
			} else if k == 1 {
				n = 16
			}
			p := r.path(rel)
			r.write(rel, n)
			r.items[i] = append(r.items[i], p)
		}
	}
	link := r.path("root/artifacts/linked.txt")
	if err := os.Symlink(r.path("outside/victim"), link); err != nil {
		r.noSymlink = true
	} else {
		kept = append(kept, link)
	}
	r.keep = kept
	for i := range nItems {
		for _, p := range r.items[i] {
			r.stamp(p, ages[w.Age[i]])
		}
	}
	for _, p := range kept {
		if p != link {
			r.stamp(p, 99*24*hour)
		}
	}
	// what is never deleted still counts: the limit is that plus the room
	limit := fixed + 2*unitSize /* the repo in use */ + int(w.Room)*unitSize + unitSize/2
	r.in = Input{Root: r.path("root"), CapBytes: int64(limit), Protect: []string{"r"}, Now: r.now,
		Folders: Folders{Temp: r.base}}
	r.write("root/r/graph/nodes.ndjson", 2*unitSize)
	r.stamp(r.path("root/r/graph/nodes.ndjson"), 9*24*hour)
	if w.Orphan {
		r.in.Orphans = func() []Orphan { return []Orphan{{Key: "b"}} }
	}
}

func (r *rig) clean() (*Plan, error) {
	p, err := MakePlan(r.in)
	if err == nil {
		_, err = Apply(p, "test", r.now)
	}
	return p, err
}

func (r *rig) Apply(a act) (err error) {
	switch a.Do {
	case "plan":
		r.plan, err = MakePlan(r.in)
		r.w.Phase = 1
	case "write":
		r.stamp(r.items[a.Item][len(r.items[a.Item])-1], ages[m5])
		r.w.Age[a.Item], r.w.Phase = m5, 2
	case "second cleaner":
		_, err = r.clean()
		r.w.Phase = 2
	case "apply":
		_, err = Apply(r.plan, "test", r.now)
		r.w.Phase = 3
	}
	return err
}

func (r *rig) Observe() (world, error) {
	w := r.w
	for i := range nItems {
		left := 0
		for _, p := range r.items[i] {
			if exists(p) {
				left++
			}
		}
		switch left {
		case 0:
			w.Age[i] = gone
		case len(r.items[i]):
		default:
			w.Lost = "part of " + itemName[i]
		}
	}
	for _, p := range r.keep {
		if !exists(p) {
			rel, _ := filepath.Rel(r.base, p)
			w.Lost = filepath.ToSlash(rel)
		}
	}
	w.Plan = [nItems]uint8{}
	if r.plan != nil {
		n := 0
		for _, it := range r.plan.Items {
			found := false
			for i := range nItems {
				for _, p := range r.items[i] {
					if it.Path == p || it.Path == filepath.Dir(p) && (i == iTool || i >= iA) || i >= iA && it.Path == r.path("root/"+string("ab"[i-iA])) {
						found = true
					}
				}
				if found {
					if n < nItems {
						w.Plan[n] = uint8(i + 1)
					}
					n++
					break
				}
			}
			if !found {
				w.Lost = "planned something that is not ours to delete: " + it.Rel
			}
		}
	}
	return w, nil
}

func conformCleanup(t *testing.T, r rules) modelcheck.Report[world, act] {
	t.Helper()
	// everything under the test's own temp folder, which is also TMPDIR, so the
	// delete primitive's test guard holds and the temp places are looked at
	base := filepath.Join(t.TempDir(), "w")
	t.Setenv("TMPDIR", base)
	t.Setenv("TMP", base)
	t.Setenv("TEMP", base)
	// two days ahead: a symlink's own time cannot be set, so this makes it old
	g := &rig{t: t, base: base, now: time.Now().Add(48 * hour).Truncate(time.Second)}
	rep := modelcheck.Conform(r.model(worlds()), modelcheck.Bound{}, g)
	if fi, err := os.Lstat(g.path("root/artifacts/linked.txt")); err == nil {
		t.Logf("the link among our files is %d bytes here (the plan skips anything of 0 bytes)", fi.Size())
	}
	if g.noSymlink {
		t.Log("symlinks unavailable here: the symlink rule was NOT checked")
	}
	t.Logf("MODEL cleanup (log writes=%v): %v", r.writeToLogPart, rep)
	return rep
}

func TestModelCleanupRules(t *testing.T) { // the model alone: fast
	rep := modelcheck.Explore(rules{}.model(worlds()), modelcheck.Bound{})
	if rep.Failure != nil || rep.Cut {
		t.Fatal(rep.Failure, rep.Cut)
	}
}

func TestConformCleanup(t *testing.T) {
	if testing.Short() {
		t.Skip("rebuilds a folder tree for every step")
	}
	if rep := conformCleanup(t, rules{}); rep.Failure != nil {
		t.Fatal(rep.Failure)
	}
}
