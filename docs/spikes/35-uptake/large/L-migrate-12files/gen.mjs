// Deterministic seed for L-migrate-12files. node gen.mjs <outdir> [--migrated]  (--migrated emits the migrated app/*.go files, used to build ref/)
import { mkdirSync, writeFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { spawnSync } from 'node:child_process';
const out = process.argv[2]; const ref = process.argv.includes('--migrated'); // build.mjs passes --ref for the fixture commit; the migrated solution lives in ref/ (built with --migrated)
const w = (p, s) => { mkdirSync(dirname(join(out, p)), { recursive: true }); writeFileSync(join(out, p), s); };

w('legacylog/legacylog.go', `// Package legacylog is the old logger that is being retired. Do not modify it.
package legacylog

import (
	"fmt"
	"io"
	"sort"
)

// Out receives every record; it defaults to discarding.
var Out io.Writer = io.Discard

func emit(level, msg string, kv []any) {
	fmt.Fprintf(Out, "%s %s", level, msg)
	for i := 0; i+1 < len(kv); i += 2 {
		fmt.Fprintf(Out, " %v=%v", kv[i], kv[i+1])
	}
	fmt.Fprintln(Out)
}

// Info logs msg with alternating key/value pairs.
func Info(msg string, kv ...any) { emit("INFO", msg, kv) }

// Warn logs msg at warning level.
func Warn(msg string, kv ...any) { emit("WARN", msg, kv) }

// Error logs msg at error level.
func Error(msg string, kv ...any) { emit("ERROR", msg, kv) }

// Debug logs msg at debug level.
func Debug(msg string, kv ...any) { emit("DEBUG", msg, kv) }

// Infof logs a formatted message at info level.
func Infof(format string, args ...any) { emit("INFO", fmt.Sprintf(format, args...), nil) }

// Errorf logs a formatted message at error level.
func Errorf(format string, args ...any) { emit("ERROR", fmt.Sprintf(format, args...), nil) }

// Fields is a logger carrying structured fields.
type Fields struct{ m map[string]any }

// WithFields returns a logger that attaches m to each record.
func WithFields(m map[string]any) *Fields { return &Fields{m: m} }

func (f *Fields) kv() []any {
	keys := make([]string, 0, len(f.m))
	for k := range f.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var kv []any
	for _, k := range keys {
		kv = append(kv, k, f.m[k])
	}
	return kv
}

// Info logs msg with the carried fields.
func (f *Fields) Info(msg string) { emit("INFO", msg, f.kv()) }

// Warn logs msg with the carried fields.
func (f *Fields) Warn(msg string) { emit("WARN", msg, f.kv()) }

// Error logs msg with the carried fields.
func (f *Fields) Error(msg string) { emit("ERROR", msg, f.kv()) }

// Debug logs msg with the carried fields.
func (f *Fields) Debug(msg string) { emit("DEBUG", msg, f.kv()) }
`);

w('logx/logx.go', `// Package logx is the new context-aware structured logger. Do not modify it.
package logx

import (
	"context"
	"fmt"
	"io"
	"sync"
)

// Entry is one captured log record.
type Entry struct {
	Level string
	Msg   string
	KV    []any
}

var (
	mu   sync.Mutex
	sink *[]Entry
	// Out receives every record; it defaults to discarding.
	Out io.Writer = io.Discard
)

func record(level, msg string, kv []any) {
	mu.Lock()
	defer mu.Unlock()
	e := Entry{Level: level, Msg: msg}
	if len(kv) > 0 {
		e.KV = append([]any(nil), kv...)
	}
	if sink != nil {
		*sink = append(*sink, e)
	}
	fmt.Fprintf(Out, "%s %s %v\\n", level, msg, e.KV)
}

// Info logs msg with alternating key/value pairs.
func Info(ctx context.Context, msg string, kv ...any) { record("INFO", msg, kv) }

// Warn logs msg at warning level.
func Warn(ctx context.Context, msg string, kv ...any) { record("WARN", msg, kv) }

// Error logs msg at error level.
func Error(ctx context.Context, msg string, kv ...any) { record("ERROR", msg, kv) }

// Debug logs msg at debug level.
func Debug(ctx context.Context, msg string, kv ...any) { record("DEBUG", msg, kv) }

// Capture starts recording every record. entries returns what was recorded so
// far (nil if nothing); stop ends the recording.
func Capture() (entries func() []Entry, stop func()) {
	mu.Lock()
	defer mu.Unlock()
	var buf []Entry
	sink = &buf
	entries = func() []Entry {
		mu.Lock()
		defer mu.Unlock()
		return append([]Entry(nil), buf...)
	}
	stop = func() {
		mu.Lock()
		defer mu.Unlock()
		sink = nil
	}
	return entries, stop
}
`);

w('MIGRATION.md', `# Migrating from legacylog to logx

Every call site in package \`app\` moves from \`fx/legacylog\` to \`fx/logx\`.
Behaviour (return values, which records are emitted, their order) must not change.
\`ctx\` is the \`context.Context\` parameter of the enclosing function.

| legacy | new |
|---|---|
| \`legacylog.Info("m", k, v)\` | \`logx.Info(ctx, "m", k, v)\` |
| \`legacylog.Warn / Error / Debug(...)\` | \`logx.Warn / Error / Debug(ctx, ...)\` (same args after ctx) |
| \`legacylog.Infof("f %d", a)\` | \`logx.Info(ctx, fmt.Sprintf("f %d", a))\` |
| \`legacylog.Errorf("f %d", a)\` | \`logx.Error(ctx, fmt.Sprintf("f %d", a))\` |
| \`legacylog.WithFields(map[string]any{"b": x, "a": y}).Info("m")\` | \`logx.Info(ctx, "m", "a", y, "b", x)\` |
| \`lg := legacylog.WithFields(m)\` then \`lg.Debug("m")\` | \`logx.Debug(ctx, "m", <the map's pairs>)\`; drop the \`lg\` variable |

Rules:

1. \`WithFields(map)\` pairs become flat key/value arguments **in sorted key order**
   (this is what legacylog printed). \`.Info/.Warn/.Error/.Debug\` map to the same level in logx.
2. Message text is unchanged. For \`Infof\`/\`Errorf\` the message is the \`fmt.Sprintf\` result
   (add the \`fmt\` import where needed).
3. Remove the \`fx/legacylog\` import from every file in \`app\`; import \`fx/logx\`.
4. Do not touch \`legacylog\`, \`logx\` or any \`*_test.go\` file.
`);

const NOUN = ['load', 'sync', 'audit', 'index', 'route', 'cache', 'quota', 'merge', 'prune', 'probe', 'seal', 'drain'];
const OPS = ['Load', 'Validate', 'Sync', 'Flush'];
const q = s => JSON.stringify(s);
// Each shape returns legacy lines (L), migrated lines (M), a needs-fmt flag, and the expected record for a call.
const SHAPES = [
  m => ({ L: [`legacylog.Info(${q(m)}, "id", id, "name", name)`], M: [`logx.Info(ctx, ${q(m)}, "id", id, "name", name)`], e: v => ['INFO', m, ['id', v.id, 'name', v.name]] }),
  m => ({ L: [`legacylog.Warn(${q(m)}, "label", label)`], M: [`logx.Warn(ctx, ${q(m)}, "label", label)`], e: v => ['WARN', m, ['label', v.label]] }),
  m => ({ L: [`legacylog.Error(${q(m)}, "n", n, "id", id)`], M: [`logx.Error(ctx, ${q(m)}, "n", n, "id", id)`], e: v => ['ERROR', m, ['n', v.n, 'id', v.id]] }),
  m => ({ L: [`legacylog.Debug(${q(m)})`], M: [`logx.Debug(ctx, ${q(m)})`], e: () => ['DEBUG', m, []] }),
  m => ({ fmt: true, L: [`legacylog.Infof(${q(m + ' id=%d name=%s')}, id, name)`], M: [`logx.Info(ctx, fmt.Sprintf(${q(m + ' id=%d name=%s')}, id, name))`], e: v => ['INFO', `${m} id=${v.id} name=${v.name}`, []] }),
  m => ({ fmt: true, L: [`legacylog.Errorf(${q(m + ' failed for %s (n=%d)')}, label, n)`], M: [`logx.Error(ctx, fmt.Sprintf(${q(m + ' failed for %s (n=%d)')}, label, n))`], e: v => ['ERROR', `${m} failed for ${v.label} (n=${v.n})`, []] }),
  m => ({ L: [`legacylog.WithFields(map[string]any{"name": name, "id": id}).Info(${q(m)})`], M: [`logx.Info(ctx, ${q(m)}, "id", id, "name", name)`], e: v => ['INFO', m, ['id', v.id, 'name', v.name]] }),
  m => ({ L: [`legacylog.WithFields(map[string]any{"n": n, "label": label}).Warn(${q(m)})`], M: [`logx.Warn(ctx, ${q(m)}, "label", label, "n", n)`], e: v => ['WARN', m, ['label', v.label, 'n', v.n]] }),
  m => ({ L: ['legacylog.WithFields(map[string]any{', '"zone": id % 5,', '"attr": name,', `}).Error(${q(m)})`], M: [`logx.Error(ctx, ${q(m)}, "attr", name, "zone", id%5)`], e: v => ['ERROR', m, ['attr', v.name, 'zone', v.id % 5]] }),
  m => ({ L: ['lg := legacylog.WithFields(map[string]any{"id": id})', `lg.Debug(${q(m)})`], M: [`logx.Debug(ctx, ${q(m)}, "id", id)`], e: v => ['DEBUG', m, ['id', v.id]] }),
];
const lit = x => typeof x === 'string' ? q(x) : String(x);
const entryLit = ([lv, msg, kv]) => `{Level: ${q(lv)}, Msg: ${q(msg)}${kv.length ? ', KV: []any{' + kv.map(lit).join(', ') + '}' : ''}},`;
const IDS = [-1, 4, 7]; const NAME = 'alpha';

for (let i = 0; i < 12; i++) {
  const P = 'svc' + String(i).padStart(2, '0'); const PN = 'Svc' + String(i).padStart(2, '0');
  const extra = i % 3; let needFmt = false;
  const bodies = []; const tcases = [];
  for (let j = 0; j < 4; j++) {
    const cnt = 2 + (j < extra ? 1 : 0); const op = OPS[(j + i) % 4]; const fn = PN + op;
    const sites = [];
    for (let s = 0; s < cnt; s++) { const sh = SHAPES[(i * 7 + j * 3 + s * 4) % 10](`${P} ${NOUN[i]} ${op.toLowerCase()}: step ${s}`); if (sh.fmt) needFmt = true; sites.push(sh); }
    const key = ref ? 'M' : 'L'; const ind = (lines, t) => lines.map(l => '\t'.repeat(t) + l).join('\n');
    const M = 3 + j, K = 7 + i;
    bodies.push(`// ${fn} ${['loads', 'checks', 'syncs', 'flushes'][(j + i) % 4]} state for one ${NOUN[i]} request and reports a result code.
// Negative ids are rejected with -1; even ids return n, odd ids return n+1.
func ${fn}(ctx context.Context, id int, name string) int {
	label := name + "-${op.toLowerCase()}"
	n := id*${M} + ${K} + len(label)
${ind(sites[0][key], 1)}
	if id < 0 {
${ind(sites[1][key], 2)}
		return -1
	}
	if id%2 == 0 {
${cnt === 3 ? ind(sites[2][key], 2) + '\n' : ''}		return n
	}
	return n + 1
}
`);
    const cases = IDS.map(id => {
      const label = NAME + '-' + op.toLowerCase(); const n = id * M + K + label.length; const v = { id, name: NAME, label, n };
      const used = id < 0 ? [0, 1] : id % 2 === 0 ? (cnt === 3 ? [0, 2] : [0]) : [0];
      const want = id < 0 ? -1 : id % 2 === 0 ? n : n + 1;
      return `\t\t{${id}, ${q(NAME)}, ${want}, []logx.Entry{\n${used.map(u => '\t\t\t' + entryLit(sites[u].e(v))).join('\n')}\n\t\t}},`;
    });
    tcases.push(`func Test${fn}(t *testing.T) {
	cases := []struct {
		id      int
		name    string
		want    int
		entries []logx.Entry
	}{
${cases.join('\n')}
	}
	for _, c := range cases {
		entries, stop := logx.Capture()
		got := ${fn}(context.Background(), c.id, c.name)
		stop()
		if got != c.want {
			t.Errorf("id=%d: got %d, want %d", c.id, got, c.want)
		}
		if !reflect.DeepEqual(entries(), c.entries) {
			t.Errorf("id=%d: entries\\n got %#v\\nwant %#v", c.id, entries(), c.entries)
		}
	}
}
`);
  }
  const imports = ref ? `import (\n\t"context"\n${needFmt ? '\t"fmt"\n' : ''}\n\t"fx/logx"\n)` : `import (\n\t"context"\n\n\t"fx/legacylog"\n)`;
  w(`app/${P}.go`, `// Package app: ${P}.go handles ${NOUN[i]} requests for the ${NOUN[(i + 5) % 12]} subsystem.
package app

${imports}

${bodies.join('\n')}`);
  w(`app/${P}_test.go`, `package app

import (
	"context"
	"reflect"
	"testing"

	"fx/logx"
)

${tcases.join('\n')}`);
}
const g = spawnSync('gofmt', ['-w', out], { encoding: 'utf8' }); if (g.status !== 0) throw new Error('gofmt: ' + g.stderr);
