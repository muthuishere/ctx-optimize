// Deterministic seed for L-read-trace-bug: a 25-stage []int pipeline, one stage has an off-by-one.
// node gen.mjs <outdir> [--ref]   (--ref accepted and ignored: the fix lives in ref/, built with --fixed)
import { mkdirSync, writeFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { spawnSync } from 'node:child_process';
const out = process.argv[2]; const fixed = process.argv.includes('--fixed');
const w = (p, s) => { mkdirSync(dirname(join(out, p)), { recursive: true }); writeFileSync(join(out, p), s); };
const T = s => s[0].toUpperCase() + s.slice(1);

const goInts = a => '[]int{' + a.join(', ') + '}';
const INPUT = [5, -3, 8, 12, 7, -1, 9, 4, 15, 6, 2, 11, -8, 13, 3, 10, -6, 14, 1, 9];
const WANT = [0, 25, 34, 34, 93];

// id, type name, stage name, param (field/ctor arg/default/validation), doc lines, expected-length body, Apply body
const ST = [
  { id: 'add', ty: 'addConst', nm: 'add-const', p: ['c', 3], doc: ['adds the constant c to every element.', 'Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tout[i] = x + s.c\n\t}\n\treturn out` },
  { id: 'mul', ty: 'mulConst', nm: 'mul-const', p: ['c', 3], doc: ['multiplies every element by the constant c.', 'Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tout[i] = x * s.c\n\t}\n\treturn out` },
  { id: 'dropfirst', ty: 'dropFirst', nm: 'drop-first', p: ['k', 1], pv: 'k < 0', doc: ['removes the first k elements.', 'If k >= len(in) the result is empty.'], el: 'max0(n - s.k)', ap: `if s.k >= len(in) {\n\t\treturn []int{}\n\t}\n\treturn append([]int(nil), in[s.k:]...)` },
  { id: 'takefirst', ty: 'takeFirst', nm: 'take-first', p: ['k', 18], pv: 'k < 0', doc: ['keeps only the first k elements.', 'If k >= len(in) the input is returned unchanged.'], el: 'min2(n, s.k)', ap: `k := s.k\n\tif k > len(in) {\n\t\tk = len(in)\n\t}\n\treturn append([]int(nil), in[:k]...)` },
  { id: 'dropmult', ty: 'dropMultiples', nm: 'drop-multiples', p: ['m', 5], pv: 'm <= 0', doc: ['removes every element that is a multiple of m', '(x % m == 0), including zero. Order is preserved.'], el: '-1', ap: `out := []int{}\n\tfor _, x := range in {\n\t\tif x%s.m != 0 {\n\t\t\tout = append(out, x)\n\t\t}\n\t}\n\treturn out` },
  { id: 'prefix', ty: 'prefixSum', nm: 'prefix-sum', doc: ['replaces out[i] by in[0] + ... + in[i] (inclusive running sum).', 'Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tsum := 0\n\tfor i, x := range in {\n\t\tsum += x\n\t\tout[i] = sum\n\t}\n\treturn out` },
  { id: 'pairsum', ty: 'pairSum', nm: 'pair-sum', doc: ['replaces the sequence by sums of neighbours:', 'out[i] = in[i] + in[i+1] for i in [0, len(in)-2].', 'The result is one element shorter (empty for len(in) < 2).'], el: 'max0(n - 1)', ap: `if len(in) < 2 {\n\t\treturn []int{}\n\t}\n\tout := make([]int, len(in)-1)\n\tfor i := 0; i+1 < len(in); i++ {\n\t\tout[i] = in[i] + in[i+1]\n\t}\n\treturn out` },
  { id: 'reverse', ty: 'reverse', nm: 'reverse', doc: ['reverses the order of the elements.', 'Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tout[len(in)-1-i] = x\n\t}\n\treturn out` },
  { id: 'dedup', ty: 'dedupAdjacent', nm: 'dedup-adjacent', doc: ['collapses runs of equal neighbours into one element.', 'Non-adjacent duplicates are kept.'], el: '-1', ap: `out := []int{}\n\tfor i, x := range in {\n\t\tif i > 0 && x == in[i-1] {\n\t\t\tcontinue\n\t\t}\n\t\tout = append(out, x)\n\t}\n\treturn out` },
  { id: 'clamp', ty: 'clampMax', nm: 'clamp-max', p: ['c', 600], doc: ['replaces every element greater than c by c.', 'Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tif x > s.c {\n\t\t\tx = s.c\n\t\t}\n\t\tout[i] = x\n\t}\n\treturn out` },
  { id: 'rotate', ty: 'rotateLeft', nm: 'rotate-left', p: ['k', 2], pv: 'k < 0', doc: ['rotates the sequence left by k positions:', 'the first k elements move to the end (k is taken modulo len(in)).', 'Length is unchanged.'], el: 'n', ap: `if len(in) == 0 {\n\t\treturn []int{}\n\t}\n\tk := s.k % len(in)\n\tout := make([]int, 0, len(in))\n\tout = append(out, in[k:]...)\n\tout = append(out, in[:k]...)\n\treturn out` },
  { id: 'diff', ty: 'diff', nm: 'diff', doc: ['replaces the sequence by first differences:', 'out[i] = in[i+1] - in[i] for i in [0, len(in)-2].', 'The result is one element shorter (empty for len(in) < 2).'], el: 'max0(n - 1)', ap: `if len(in) < 2 {\n\t\treturn []int{}\n\t}\n\tout := make([]int, len(in)-1)\n\tfor i := 0; i+1 < len(in); i++ {\n\t\tout[i] = in[i+1] - in[i]\n\t}\n\treturn out` },
  { id: 'sqodd', ty: 'squareOdd', nm: 'square-odd', doc: ['squares every odd element (x % 2 != 0) and leaves even', 'elements alone. Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tif x%2 != 0 {\n\t\t\tx = x * x\n\t\t}\n\t\tout[i] = x\n\t}\n\treturn out` },
  { id: 'abs', ty: 'absAll', nm: 'abs-all', doc: ['replaces every element by its absolute value.', 'Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tif x < 0 {\n\t\t\tx = -x\n\t\t}\n\t\tout[i] = x\n\t}\n\treturn out` },
  { id: 'modall', ty: 'modAll', nm: 'mod-all', p: ['m', 101], pv: 'm <= 0', doc: ['reduces every element modulo m into [0, m-1]', '(the result is never negative). Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tout[i] = ((x % s.m) + s.m) % s.m\n\t}\n\treturn out` },
  { id: 'addindex', ty: 'addIndex', nm: 'add-index', doc: ['adds the zero-based position to every element:', 'out[i] = in[i] + i. Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tout[i] = x + i\n\t}\n\treturn out` },
  { id: 'windowmax', ty: 'windowMax', nm: 'window-max', p: ['w', 3], pv: 'w <= 0', doc: ['slides a window of width w over the sequence and emits the', 'maximum of each window: out[i] = max(in[i], ..., in[i+w-1]) for every', 'i such that the whole window fits, i.e. i in [0, len(in)-w].', 'The result has len(in)-w+1 elements (empty if w > len(in)).'], el: 'max0(n - s.w + 1)', ap: `out := []int{}\n\tfor i := 0; i+s.w ${'<= '}len(in); i++ {\n\t\tm := in[i]\n\t\tfor j := i + 1; j < i+s.w; j++ {\n\t\t\tif in[j] > m {\n\t\t\t\tm = in[j]\n\t\t\t}\n\t\t}\n\t\tout = append(out, m)\n\t}\n\treturn out`, bug: ['i+s.w <= len(in)', 'i+s.w < len(in)'] },
  { id: 'keepeven', ty: 'keepEvenIndex', nm: 'keep-even-index', doc: ['keeps the elements at even positions 0, 2, 4, ... and', 'drops those at odd positions. The result has (len(in)+1)/2 elements.'], el: '(n + 1) / 2', ap: `out := []int{}\n\tfor i := 0; i < len(in); i += 2 {\n\t\tout = append(out, in[i])\n\t}\n\treturn out` },
  { id: 'takelast', ty: 'takeLast', nm: 'take-last', p: ['k', 8], pv: 'k < 0', doc: ['keeps only the last k elements.', 'If k >= len(in) the input is returned unchanged.'], el: 'min2(n, s.k)', ap: `k := s.k\n\tif k > len(in) {\n\t\tk = len(in)\n\t}\n\treturn append([]int(nil), in[len(in)-k:]...)` },
  { id: 'droplast', ty: 'dropLast', nm: 'drop-last', p: ['k', 1], pv: 'k < 0', doc: ['removes the last k elements.', 'If k >= len(in) the result is empty.'], el: 'max0(n - s.k)', ap: `if s.k >= len(in) {\n\t\treturn []int{}\n\t}\n\treturn append([]int(nil), in[:len(in)-s.k]...)` },
  { id: 'runmax', ty: 'runningMax', nm: 'running-max', doc: ['replaces out[i] by max(in[0], ..., in[i]).', 'Length is unchanged.'], el: 'n', ap: `out := make([]int, len(in))\n\tfor i, x := range in {\n\t\tif i > 0 && out[i-1] > x {\n\t\t\tx = out[i-1]\n\t\t}\n\t\tout[i] = x\n\t}\n\treturn out` },
  { id: 'sort', ty: 'sortAsc', nm: 'sort-asc', doc: ['sorts the elements in ascending order.', 'Length is unchanged.'], el: 'n', imp: 'sort', ap: `out := append([]int(nil), in...)\n\tsort.Ints(out)\n\treturn out` },
  { id: 'dropbelow', ty: 'dropBelow', nm: 'drop-below', p: ['t', 5], doc: ['removes every element smaller than the threshold t', '(keeps x >= t). Order is preserved.'], el: '-1', ap: `out := []int{}\n\tfor _, x := range in {\n\t\tif x >= s.t {\n\t\t\tout = append(out, x)\n\t\t}\n\t}\n\treturn out` },
  { id: 'submin', ty: 'subtractMin', nm: 'subtract-min', doc: ['subtracts the smallest element from every element so the', 'minimum becomes 0. Empty input stays empty. Length is unchanged.'], el: 'n', ap: `if len(in) == 0 {\n\t\treturn []int{}\n\t}\n\tmin := in[0]\n\tfor _, x := range in[1:] {\n\t\tif x < min {\n\t\t\tmin = x\n\t\t}\n\t}\n\tout := make([]int, len(in))\n\tfor i, x := range in {\n\t\tout[i] = x - min\n\t}\n\treturn out` },
  { id: 'appendsum', ty: 'appendSum', nm: 'append-sum', doc: ['appends the sum of all elements as one extra last element.', 'The result has len(in)+1 elements.'], el: 'n + 1', ap: `sum := 0\n\tfor _, x := range in {\n\t\tsum += x\n\t}\n\tout := append([]int(nil), in...)\n\treturn append(out, sum)` },
];
const ORDER = ST.map(s => s.id);

w('pipeline/core.go', `// Package pipeline runs a fixed chain of small integer-sequence stages.
//
// Each stage lives in its own stageNN_*.go file, documents exactly what it does,
// and never mutates its input. Default returns the production chain.
package pipeline

// Stage is one step of the pipeline.
type Stage interface {
	// Name is the stable, unique stage name.
	Name() string
	// Describe returns a one-line human description including parameters.
	Describe() string
	// Apply transforms in into a fresh slice; in is never modified.
	Apply(in []int) []int
}

// lengthExpecter is implemented by stages whose output length depends only on
// the input length. expectLen returns -1 when it does not.
type lengthExpecter interface {
	expectLen(n int) int
}

// Run feeds in through every stage in order.
func Run(stages []Stage, in []int) []int {
	cur := append([]int(nil), in...)
	for _, st := range stages {
		cur = st.Apply(cur)
	}
	return cur
}

// Default returns the production chain: 25 stages, applied in this order.
func Default() []Stage {
	return []Stage{
${ST.map((s, i) => `\t\tnew${T(s.ty)}(),`).join('\n')}
	}
}

// Names lists the stage names in order.
func Names(stages []Stage) []string {
	out := make([]string, len(stages))
	for i, s := range stages {
		out[i] = s.Name()
	}
	return out
}
`);

w('pipeline/util_ints.go', `package pipeline

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max2(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func sum(xs []int) int {
	t := 0
	for _, x := range xs {
		t += x
	}
	return t
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
`);

w('pipeline/planner.go', `package pipeline

// Plan predicts the output length of a chain for an input of n elements.
// ok is false as soon as a stage's output length is data dependent.
func Plan(stages []Stage, n int) (length int, ok bool) {
	for _, st := range stages {
		le, has := st.(lengthExpecter)
		if !has {
			return 0, false
		}
		n = le.expectLen(n)
		if n < 0 {
			return 0, false
		}
	}
	return n, true
}

// Lengths records the length after every stage for the given input.
func Lengths(stages []Stage, in []int) []int {
	cur := append([]int(nil), in...)
	out := make([]int, 0, len(stages))
	for _, st := range stages {
		cur = st.Apply(cur)
		out = append(out, len(cur))
	}
	return out
}
`);

w('pipeline/stats.go', `package pipeline

import "fmt"

// Summary holds basic statistics of a sequence.
type Summary struct {
	Len, Min, Max, Sum int
}

// Summarize computes the Summary of xs (all zero for an empty slice).
func Summarize(xs []int) Summary {
	if len(xs) == 0 {
		return Summary{}
	}
	s := Summary{Len: len(xs), Min: xs[0], Max: xs[0]}
	for _, x := range xs {
		if x < s.Min {
			s.Min = x
		}
		if x > s.Max {
			s.Max = x
		}
		s.Sum += x
	}
	return s
}

// String renders the summary on one line.
func (s Summary) String() string {
	return fmt.Sprintf("len=%d min=%d max=%d sum=%d", s.Len, s.Min, s.Max, s.Sum)
}
`);

w('pipeline/format.go', `package pipeline

import (
	"fmt"
	"strings"
)

// Format renders a sequence as "[a b c]" with at most limit elements shown.
func Format(xs []int, limit int) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range xs {
		if limit > 0 && i >= limit {
			fmt.Fprintf(&b, " ...+%d", len(xs)-i)
			break
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%d", x)
	}
	b.WriteByte(']')
	return b.String()
}

// Describe lists every stage description, one per line.
func Describe(stages []Stage) string {
	lines := make([]string, len(stages))
	for i, s := range stages {
		lines[i] = fmt.Sprintf("%02d %s", i+1, s.Describe())
	}
	return strings.Join(lines, "\\n")
}
`);

w('pipeline/pipeline_test.go', `package pipeline

import (
	"reflect"
	"testing"
)

func TestDefaultPipeline(t *testing.T) {
	in := ${goInts(INPUT)}
	want := ${goInts(WANT)}
	got := Run(Default(), in)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Run(Default(), %v):\\nexpected %v\\n     got %v", in, want, got)
	}
}

func TestRunDoesNotMutateInput(t *testing.T) {
	in := []int{3, 1, 2}
	Run(Default(), in)
	if !reflect.DeepEqual(in, []int{3, 1, 2}) {
		t.Errorf("input mutated: %v", in)
	}
}

func TestStageCountAndNames(t *testing.T) {
	st := Default()
	if len(st) != ${ST.length} {
		t.Fatalf("stages = %d, want ${ST.length}", len(st))
	}
	seen := map[string]bool{}
	for _, s := range Names(st) {
		if seen[s] {
			t.Errorf("duplicate stage name %q", s)
		}
		seen[s] = true
	}
}

func TestEmptyChain(t *testing.T) {
	got := Run(nil, []int{4, 5})
	if !reflect.DeepEqual(got, []int{4, 5}) {
		t.Errorf("empty chain changed input: %v", got)
	}
}
`);

ST.forEach((s, i) => {
  const num = String(i + 1).padStart(2, '0'); const ty = s.ty; const hasP = !!s.p;
  const [pf, pdef] = s.p || [];
  let ap = s.ap; if (s.bug && !fixed) ap = ap.replace(s.bug[0], () => s.bug[1]);
  const imp = s.imp ? `import (\n\t"fmt"\n\t"${s.imp}"\n)` : `import "fmt"`;
  const src = `package pipeline

${imp}

// ${ty} (stage ${num}) ${s.doc.join('\n// ')}
//
// It never modifies its input and always returns a freshly allocated slice.
type ${ty} struct {${hasP ? `\n\t${pf} int\n` : ''}}

// new${T(ty)} returns the stage with its production parameters.
func new${T(ty)}() ${ty} {
${hasP ? `\ts := ${ty}{${pf}: ${pdef}}\n${s.pv ? `\tif s.${s.pv} {\n\t\tpanic(fmt.Sprintf("pipeline: bad ${s.nm} parameter %d", s.${pf}))\n\t}\n` : ''}\treturn s` : `\treturn ${ty}{}`}
}

// Name implements Stage.
func (s ${ty}) Name() string { return "${s.nm}" }

// Describe implements Stage.
func (s ${ty}) Describe() string {
${hasP ? `\treturn fmt.Sprintf("%s (${pf}=%d)", s.Name(), s.${pf})` : `\treturn fmt.Sprint(s.Name(), " (no parameters)")`}
}

// Params returns the stage parameters by name.
func (s ${ty}) Params() map[string]int {
${hasP ? `\treturn map[string]int{"${pf}": s.${pf}}` : '\treturn map[string]int{}'}
}

// Cost estimates the number of element visits for an input of n elements.
func (s ${ty}) Cost(n int) int {
	return ${s.id === 'sort' ? 'n * (n/2 + 1)' : s.id === 'windowmax' ? 'n * s.w' : 'n'}
}

// Pure reports that the stage has no side effects and is deterministic.
func (s ${ty}) Pure() bool { return true }

// String implements fmt.Stringer.
func (s ${ty}) String() string { return s.Describe() }

// expectLen is the output length for an input of n elements (-1: data dependent).
func (s ${ty}) expectLen(n int) int {
${s.el === '-1' ? '\t_ = n\n\treturn -1' : (s.el.includes('s.') ? '' : '') + '\treturn ' + s.el}
}

// Apply implements Stage.
func (s ${ty}) Apply(in []int) []int {
	${ap}
}
`;
  w(`pipeline/stage${num}_${s.id}.go`, src);
});

// ---- supporting (non-stage) files: tracing, validation, histogram, chunking, comparison, report ----
w('pipeline/trace.go', `package pipeline

import (
	"fmt"
	"strings"
)

// Step is one recorded stage execution.
type Step struct {
	Index  int
	Name   string
	In     []int
	Out    []int
	Summary Summary
}

// Trace records every intermediate result of a run.
type Trace struct {
	Steps []Step
}

// RunTraced behaves like Run but also records each stage's input and output.
func RunTraced(stages []Stage, in []int) ([]int, *Trace) {
	tr := &Trace{}
	cur := append([]int(nil), in...)
	for i, st := range stages {
		next := st.Apply(cur)
		tr.Steps = append(tr.Steps, Step{
			Index:   i + 1,
			Name:    st.Name(),
			In:      cur,
			Out:     next,
			Summary: Summarize(next),
		})
		cur = next
	}
	return cur, tr
}

// Last returns the final step, or false for an empty trace.
func (t *Trace) Last() (Step, bool) {
	if len(t.Steps) == 0 {
		return Step{}, false
	}
	return t.Steps[len(t.Steps)-1], true
}

// Find returns the first step with the given stage name.
func (t *Trace) Find(name string) (Step, bool) {
	for _, s := range t.Steps {
		if s.Name == name {
			return s, true
		}
	}
	return Step{}, false
}

// String renders the trace, one stage per line.
func (t *Trace) String() string {
	var b strings.Builder
	for _, s := range t.Steps {
		fmt.Fprintf(&b, "%02d %-16s %s\\n", s.Index, s.Name, Format(s.Out, 12))
	}
	return b.String()
}

// Diverge returns the index of the first step whose output differs from the
// same step of other, or -1 if the common prefix of both traces is identical.
func (t *Trace) Diverge(other *Trace) int {
	n := min2(len(t.Steps), len(other.Steps))
	for i := 0; i < n; i++ {
		if !equal(t.Steps[i].Out, other.Steps[i].Out) {
			return i
		}
	}
	return -1
}
`);

w('pipeline/options.go', `package pipeline

import "errors"

// Options tune how a chain is executed by RunWith.
type Options struct {
	// MaxLen aborts the run when an intermediate result grows beyond this
	// many elements (0 means no limit).
	MaxLen int
	// MinLen aborts the run when an intermediate result is shorter than this.
	MinLen int
	// StopAfter limits the run to the first N stages (0 means all).
	StopAfter int
}

// ErrTooLong is returned when MaxLen is exceeded.
var ErrTooLong = errors.New("pipeline: intermediate result too long")

// ErrTooShort is returned when MinLen is not reached.
var ErrTooShort = errors.New("pipeline: intermediate result too short")

// RunWith runs the chain honoring opts.
func RunWith(stages []Stage, in []int, opts Options) ([]int, error) {
	cur := append([]int(nil), in...)
	for i, st := range stages {
		if opts.StopAfter > 0 && i >= opts.StopAfter {
			break
		}
		cur = st.Apply(cur)
		if opts.MaxLen > 0 && len(cur) > opts.MaxLen {
			return cur, ErrTooLong
		}
		if len(cur) < opts.MinLen {
			return cur, ErrTooShort
		}
	}
	return cur, nil
}

// Prefix returns the first n stages of the chain.
func Prefix(stages []Stage, n int) []Stage {
	if n > len(stages) {
		n = len(stages)
	}
	if n < 0 {
		n = 0
	}
	return stages[:n]
}

// Without returns the chain with the named stage removed.
func Without(stages []Stage, name string) []Stage {
	out := make([]Stage, 0, len(stages))
	for _, s := range stages {
		if s.Name() != name {
			out = append(out, s)
		}
	}
	return out
}
`);

w('pipeline/validate.go', `package pipeline

import "fmt"

// Limits describes the accepted shape of pipeline input.
type Limits struct {
	MinLen int
	MaxLen int
	MinVal int
	MaxVal int
}

// DefaultLimits are the limits enforced by the API in front of the pipeline.
var DefaultLimits = Limits{MinLen: 1, MaxLen: 4096, MinVal: -1 << 30, MaxVal: 1 << 30}

// Check validates xs against the limits.
func (l Limits) Check(xs []int) error {
	if len(xs) < l.MinLen {
		return fmt.Errorf("pipeline: input has %d elements, need at least %d", len(xs), l.MinLen)
	}
	if len(xs) > l.MaxLen {
		return fmt.Errorf("pipeline: input has %d elements, at most %d allowed", len(xs), l.MaxLen)
	}
	for i, x := range xs {
		if x < l.MinVal || x > l.MaxVal {
			return fmt.Errorf("pipeline: element %d (%d) outside [%d, %d]", i, x, l.MinVal, l.MaxVal)
		}
	}
	return nil
}

// Checked validates in against DefaultLimits and then runs the default chain.
func Checked(in []int) ([]int, error) {
	if err := DefaultLimits.Check(in); err != nil {
		return nil, err
	}
	return Run(Default(), in), nil
}

// ValidateChain reports configuration mistakes in a chain: nil stages and
// duplicate names.
func ValidateChain(stages []Stage) error {
	seen := map[string]int{}
	for i, s := range stages {
		if s == nil {
			return fmt.Errorf("pipeline: stage %d is nil", i+1)
		}
		if j, dup := seen[s.Name()]; dup {
			return fmt.Errorf("pipeline: stage %d repeats the name of stage %d (%s)", i+1, j, s.Name())
		}
		seen[s.Name()] = i + 1
	}
	return nil
}
`);

w('pipeline/histogram.go', `package pipeline

import (
	"fmt"
	"sort"
	"strings"
)

// Histogram counts how often each value occurs.
type Histogram struct {
	counts map[int]int
	total  int
}

// NewHistogram builds the histogram of xs.
func NewHistogram(xs []int) *Histogram {
	h := &Histogram{counts: map[int]int{}}
	for _, x := range xs {
		h.counts[x]++
		h.total++
	}
	return h
}

// Count returns how many times v occurs.
func (h *Histogram) Count(v int) int { return h.counts[v] }

// Total returns the number of observed elements.
func (h *Histogram) Total() int { return h.total }

// Values returns the distinct values in ascending order.
func (h *Histogram) Values() []int {
	vs := make([]int, 0, len(h.counts))
	for v := range h.counts {
		vs = append(vs, v)
	}
	sort.Ints(vs)
	return vs
}

// Mode returns the most frequent value (smallest on ties) and its count.
func (h *Histogram) Mode() (value, count int) {
	for _, v := range h.Values() {
		if c := h.counts[v]; c > count {
			value, count = v, c
		}
	}
	return value, count
}

// Render draws a text bar chart, one value per line.
func (h *Histogram) Render() string {
	var b strings.Builder
	for _, v := range h.Values() {
		fmt.Fprintf(&b, "%6d | %s (%d)\\n", v, strings.Repeat("#", h.counts[v]), h.counts[v])
	}
	return b.String()
}

// Percentile returns the value at percentile p (0..100) of the sorted data
// using the nearest-rank method; it returns 0 for an empty histogram.
func (h *Histogram) Percentile(p int) int {
	if h.total == 0 {
		return 0
	}
	rank := (p*h.total + 99) / 100
	if rank < 1 {
		rank = 1
	}
	seen := 0
	for _, v := range h.Values() {
		seen += h.counts[v]
		if seen >= rank {
			return v
		}
	}
	return 0
}
`);

w('pipeline/chunk.go', `package pipeline

// Chunks splits xs into consecutive slices of at most size elements.
// The last chunk may be shorter. size <= 0 yields a single chunk.
func Chunks(xs []int, size int) [][]int {
	if size <= 0 || len(xs) == 0 {
		return [][]int{append([]int(nil), xs...)}
	}
	var out [][]int
	for start := 0; start < len(xs); start += size {
		end := start + size
		if end > len(xs) {
			end = len(xs)
		}
		out = append(out, append([]int(nil), xs[start:end]...))
	}
	return out
}

// RunChunked runs the chain on every chunk independently and concatenates the
// results. It is only equivalent to Run for chains whose stages are local.
func RunChunked(stages []Stage, xs []int, size int) []int {
	var out []int
	for _, c := range Chunks(xs, size) {
		out = append(out, Run(stages, c)...)
	}
	return out
}

// Flatten concatenates the slices in order.
func Flatten(parts [][]int) []int {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]int, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// Zip pairs up a and b element by element up to the shorter length.
func Zip(a, b []int) [][2]int {
	n := min2(len(a), len(b))
	out := make([][2]int, n)
	for i := 0; i < n; i++ {
		out[i] = [2]int{a[i], b[i]}
	}
	return out
}

// Take returns the first n elements of xs (or all of them).
func Take(xs []int, n int) []int {
	return append([]int(nil), xs[:min2(max0(n), len(xs))]...)
}
`);

w('pipeline/cmp.go', `package pipeline

import "fmt"

// Delta describes the first difference between two sequences.
type Delta struct {
	Index int
	A, B  int
	LenA  int
	LenB  int
}

// Compare returns nil when a and b are identical, otherwise the first difference.
func Compare(a, b []int) *Delta {
	n := min2(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return &Delta{Index: i, A: a[i], B: b[i], LenA: len(a), LenB: len(b)}
		}
	}
	if len(a) != len(b) {
		return &Delta{Index: n, A: -1, B: -1, LenA: len(a), LenB: len(b)}
	}
	return nil
}

// String renders the delta for humans.
func (d *Delta) String() string {
	if d == nil {
		return "identical"
	}
	if d.Index >= min2(d.LenA, d.LenB) {
		return fmt.Sprintf("length differs: %d vs %d", d.LenA, d.LenB)
	}
	return fmt.Sprintf("element %d differs: %d vs %d", d.Index, d.A, d.B)
}

// Equivalent reports whether two chains agree on every given input.
func Equivalent(a, b []Stage, inputs [][]int) bool {
	for _, in := range inputs {
		if Compare(Run(a, in), Run(b, in)) != nil {
			return false
		}
	}
	return true
}

// MaxAbsDiff returns the largest absolute element difference over the common
// prefix of a and b.
func MaxAbsDiff(a, b []int) int {
	m := 0
	for i := 0; i < min2(len(a), len(b)); i++ {
		d := a[i] - b[i]
		if d < 0 {
			d = -d
		}
		m = max2(m, d)
	}
	return m
}
`);

w('pipeline/report.go', `package pipeline

import (
	"fmt"
	"strings"
)

// Report summarizes a run of the default chain for the admin page.
type Report struct {
	Input   Summary
	Output  Summary
	Stages  int
	Lengths []int
	Planned int
	Plannable bool
}

// BuildReport runs the default chain on in and collects the report data.
func BuildReport(in []int) Report {
	st := Default()
	out := Run(st, in)
	planned, ok := Plan(st, len(in))
	return Report{
		Input:     Summarize(in),
		Output:    Summarize(out),
		Stages:    len(st),
		Lengths:   Lengths(st, in),
		Planned:   planned,
		Plannable: ok,
	}
}

// String renders the report as multi-line text.
func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "input:  %s\\n", r.Input)
	fmt.Fprintf(&b, "output: %s\\n", r.Output)
	fmt.Fprintf(&b, "stages: %d\\n", r.Stages)
	if r.Plannable {
		fmt.Fprintf(&b, "planned length: %d\\n", r.Planned)
	} else {
		b.WriteString("planned length: data dependent\\n")
	}
	fmt.Fprintf(&b, "lengths: %v\\n", r.Lengths)
	return b.String()
}

// TotalCost sums the estimated cost of every stage for n input elements.
func TotalCost(stages []Stage, n int) int {
	total := 0
	for _, s := range stages {
		if c, ok := s.(interface{ Cost(int) int }); ok {
			total += c.Cost(n)
		}
	}
	return total
}
`);

w('pipeline/sampling.go', `package pipeline

// rng is a tiny deterministic linear congruential generator used by tests and
// the benchmark harness; it must not be used for anything security related.
type rng struct{ state uint64 }

func newRNG(seed uint64) *rng { return &rng{state: seed*6364136223846793005 + 1442695040888963407} }

func (r *rng) next() uint64 {
	r.state = r.state*6364136223846793005 + 1442695040888963407
	return r.state >> 33
}

// Intn returns a pseudo-random value in [0, n).
func (r *rng) Intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(r.next() % uint64(n))
}

// RandomInput builds a reproducible input of length n with values in [lo, hi].
func RandomInput(seed uint64, n, lo, hi int) []int {
	r := newRNG(seed)
	out := make([]int, n)
	span := hi - lo + 1
	for i := range out {
		out[i] = lo + r.Intn(span)
	}
	return out
}

// Shuffled returns a deterministic permutation of xs (Fisher-Yates).
func Shuffled(seed uint64, xs []int) []int {
	r := newRNG(seed)
	out := append([]int(nil), xs...)
	for i := len(out) - 1; i > 0; i-- {
		j := r.Intn(i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return out
}
`);

const g = spawnSync('gofmt', ['-w', out], { encoding: 'utf8' }); if (g.status !== 0) throw new Error('gofmt: ' + g.stderr);
