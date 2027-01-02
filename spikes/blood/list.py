"""list.py OUT BROKEN_DIR REPO... : 'language id<TAB>path' for every file the 13 built-in parsers read,
plus a damaged copy of every 7th file (cut in half, or a slice removed) in BROKEN_DIR."""
import os, sys
IDS = {0: '.go', 1: '.py', 2: '.js .mjs .cjs .jsx', 3: '.ts .mts .cts', 4: '.tsx', 5: '.java', 6: '.c .h',
       7: '.cpp .cc .cxx .hpp .hh .hxx', 8: '.cs', 9: '.rs', 10: '.zig', 11: '.sql', 12: '.blood'}
EXT = {e: i for i, es in IDS.items() for e in es.split()}
out, broken, *repos = sys.argv[1:]
os.makedirs(broken, exist_ok=True)
rows = []
for r in repos:
    for d, ds, fs in os.walk(r):
        ds[:] = sorted(x for x in ds if x not in ('.git', 'node_modules'))
        for f in sorted(fs):
            p = os.path.join(d, f)
            i = EXT.get(os.path.splitext(f)[1])
            if i is not None and os.path.isfile(p) and not os.path.islink(p) and '\t' not in p and '\n' not in p and os.path.getsize(p) < 2_000_000:
                rows.append((i, p))
bad = []
for n, (i, p) in enumerate(rows[::7]):
    b = open(p, 'rb').read()
    b = b[:len(b) // 2] if n % 2 else b[:len(b) // 3] + b[len(b) // 3 + 40:]
    q = os.path.join(broken, f'{n}{os.path.splitext(p)[1]}')
    open(q, 'wb').write(b)
    bad.append((i, q))
open(out, 'w', encoding='utf-8', newline='\n').write(''.join(f'{i}\t{p}\n' for i, p in rows + bad))
print(len(rows), 'files,', len(bad), 'damaged')
