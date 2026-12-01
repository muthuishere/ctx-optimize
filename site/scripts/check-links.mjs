// Walks dist/ and verifies every internal href/src under /ctx-optimize/ resolves
// to a built file, and that every #anchor exists as an id in the target page.
// Usage: npm run build && node scripts/check-links.mjs   (or: npm run check)
import fs from 'node:fs';
import path from 'node:path';

const BASE = '/ctx-optimize/';
const dist = path.resolve('dist');
if (!fs.existsSync(dist)) {
	console.error('dist/ missing: run npm run build first');
	process.exit(2);
}

const walk = (d) =>
	fs.readdirSync(d, { withFileTypes: true }).flatMap((e) =>
		e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)],
	);
const files = walk(dist);
const htmls = files.filter((f) => f.endsWith('.html'));

const resolve = (p) => {
	const rel = p.slice(BASE.length);
	for (const c of [rel, path.join(rel, 'index.html'), rel + '.html']) {
		const f = path.join(dist, c);
		if (fs.existsSync(f) && fs.statSync(f).isFile()) return f;
	}
	return null;
};

const ids = new Map();
const idsOf = (f) => {
	if (!ids.has(f)) {
		const s = fs.readFileSync(f, 'utf8');
		ids.set(f, new Set([...s.matchAll(/\sid="([^"]+)"/g)].map((m) => m[1])));
	}
	return ids.get(f);
};

const bad = [];
let n = 0;
for (const page of htmls) {
	const s = fs.readFileSync(page, 'utf8');
	for (const m of s.matchAll(/\s(?:href|src)="(\/ctx-optimize\/[^"]*)"/g)) {
		n++;
		const [pathPart, hash] = m[1].split('#');
		const clean = pathPart.split('?')[0];
		const target = resolve(clean);
		const from = path.relative(dist, page);
		if (!target) {
			bad.push(from + ' -> ' + m[1] + ' (no such file)');
			continue;
		}
		if (hash && target.endsWith('.html') && !idsOf(target).has(decodeURIComponent(hash))) {
			bad.push(from + ' -> ' + m[1] + ' (no such anchor)');
		}
	}
}
const uniq = [...new Set(bad)];
console.log('checked ' + n + ' links in ' + htmls.length + ' pages: ' + uniq.length + ' broken');
for (const b of uniq) console.log('  ' + b);
process.exit(uniq.length ? 1 : 0);
