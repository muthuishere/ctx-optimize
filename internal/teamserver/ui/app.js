'use strict';
const $ = id => document.getElementById(id);
const say = (text, bad) => { $('msg').textContent = text || ''; $('msg').className = bad ? 'bad' : ''; };

async function call(method, path, body) {
  const r = await fetch(path, {method, headers: {'X-Ctx': '1', 'Content-Type': 'application/json'}, body: body && JSON.stringify(body)});
  if (r.ok) return r.status === 204 ? null : r;
  let msg = r.statusText;
  try { msg = (await r.json()).error || msg; } catch {}
  if (r.status === 401 && path !== 'v1/session') signedOut();
  throw new Error(msg);
}

function signedOut() {
  $('app').hidden = $('out').hidden = true;
  $('signin').hidden = false;
  $('token').focus();
}

// on runs a form or button once at a time and shows what went wrong.
function on(el, event, fn) {
  el.addEventListener(event, async e => {
    e.preventDefault();
    const b = el.tagName === 'FORM' ? el.querySelector('button') : el;
    b.disabled = true;
    say('');
    try { await fn(); } catch (err) { say(err.message, true); }
    b.disabled = false;
  });
}

const age = t => {
  const m = Math.max(0, Math.round((Date.now() - new Date(t)) / 60000));
  return m < 60 ? m + ' min ago' : m < 2880 ? Math.round(m / 60) + ' h ago' : Math.round(m / 1440) + ' days ago';
};

async function load() {
  const d = await (await call('GET', 'v1/repos')).json();
  $('signin').hidden = true;
  $('app').hidden = $('out').hidden = false;
  for (const el of document.querySelectorAll('[data-admin]')) el.hidden = !d.admin;
  $('onboard').hidden = !d.admin || !d.syncs;
  $('none').hidden = d.repos.length > 0;
  const chosen = $('repo').value;
  $('repo').replaceChildren(...d.repos.map(r => new Option(r.id, r.id, false, r.id === chosen)));
  $('repos').replaceChildren(...d.repos.flatMap(r => {
    const tr = document.createElement('tr');
    const cell = text => { const td = tr.insertCell(); td.textContent = text; return td; };
    cell(r.id + (r.branch ? ' (' + r.branch + ')' : ''));
    cell(r.commit.slice(0, 7));
    cell(age(r.built));
    cell(Math.max(1, Math.round(r.bytes / 1048576)) + ' MB');
    const act = cell('');
    if (d.admin) {
      if (d.syncs) act.append(button('Sync', () => job('sync', {repo: r.id})));
      act.append(button('Remove', async () => {
        if (confirm('Remove ' + r.id + ' from this server?')) await job('remove', {repo: r.id});
      }));
    }
    if (!r.error) return [tr];
    const er = document.createElement('tr'), td = er.insertCell();
    td.colSpan = 5; td.className = 'bad'; td.textContent = 'Last sync failed: ' + r.error;
    return [tr, er];
  }));
  if (d.admin) await loadSettings();
}

function button(text, fn) {
  const b = document.createElement('button');
  b.type = 'button'; b.textContent = text;
  on(b, 'click', fn);
  return b;
}

// job follows an onboard, sync or remove line by line until it ends.
async function job(what, body) {
  const out = $('progress');
  out.hidden = false; out.textContent = '';
  const r = await call('POST', 'v1/repos/' + what, body);
  const rd = r.body.pipeThrough(new TextDecoderStream()).getReader();
  let rest = '', done = false;
  for (;;) {
    const {value, done: end} = await rd.read();
    if (end) break;
    const lines = (rest + value).split('\n');
    rest = lines.pop();
    for (const l of lines.filter(Boolean)) {
      const p = JSON.parse(l);
      if (p.say) out.textContent += p.say + '\n';
      if (p.error) { await load(); throw new Error(p.error); }
      done = done || !!p.done;
    }
  }
  await load();
  if (!done) throw new Error('The connection ended before the server was done.');
}

let locked = {hosts: {}};
async function loadSettings() {
  if (document.activeElement && $('settings').contains(document.activeElement)) return; // do not overwrite typing
  const d = await (await call('GET', 'v1/settings')).json();
  locked = d.locked;
  $('allow').value = (d.locked.allow || d.git.allow || []).join('\n');
  $('allow').readOnly = !!d.locked.allow;
  $('allowlock').hidden = !d.locked.allow;
  $('hosts').value = Object.entries(d.git.hosts || {}).map(([h, l]) => h + ' ' + (l.login || 'machine')).join('\n');
  const lh = Object.entries(d.locked.hosts || {}).map(([h, l]) => h + ' ' + (l.login || 'machine'));
  $('hostlock').hidden = !lh.length;
  $('hostlock').textContent = 'Set in server.yaml: ' + lh.join(', ');
}

const lines = id => $(id).value.split('\n').map(l => l.trim()).filter(Boolean);

on($('signin'), 'submit', async () => {
  const token = $('token').value;
  $('token').value = '';
  await call('POST', 'v1/session', {token});
  await load();
});
on($('out'), 'click', async () => { await call('DELETE', 'v1/session'); location.reload(); });
on($('ask'), 'submit', async () => {
  const t0 = performance.now();
  const a = await (await call('POST', 'v1/lookup', {verb: $('verb').value, repo: $('repo').value, args: [$('q').value]})).json();
  $('from').textContent = a.repo + ' at ' + a.commit.slice(0, 7) + ', built ' + age(a.built) + ', ' + Math.round(performance.now() - t0) + ' ms';
  $('answer').hidden = false;
  $('answer').textContent = (a.out + (a.err || '')) || 'Nothing found.';
});
on($('onboard'), 'submit', async () => {
  await job('onboard', {repo: $('newrepo').value.trim(), branch: $('branch').value.trim()});
  $('newrepo').value = $('branch').value = '';
});
on($('settings'), 'submit', async () => {
  const hosts = {};
  for (const l of lines('hosts')) { const [h, ...x] = l.split(/\s+/); hosts[h] = {login: x.join(' ')}; }
  await call('PUT', 'v1/settings', {git: {allow: locked.allow ? [] : lines('allow'), hosts}});
  say('Saved.');
});
on($('test'), 'submit', async () => {
  const d = await (await call('POST', 'v1/settings/test', {repo: $('testrepo').value.trim()})).json();
  say('Works: the newest commit is ' + d.commit.slice(0, 7) + '.');
});
load().catch(e => { if ($('signin').hidden) say(e.message, true); else say(''); });
