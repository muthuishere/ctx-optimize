import { useEffect, useState } from 'react'
import { api, mutate } from '../api'

// Every switch, per scope, with the effective value and why (ADR 2026-12-06-config-scope, 11).
// A write goes to exactly ONE scope's file: the machine config (Global) or the project's
// .ctxoptimize/config.json found from the path (Project).

interface Row {
  key: string
  label: string
  class: 'plain' | 'gated' | 'master'
  default: string
  global: string
  project: string
  effective: string
  source: string
  why: string
}

interface ScopeState {
  global_file: string
  project_dir: string
  project_file: string
  switches: Row[]
}

export default function Scope() {
  const [scope, setScope] = useState<'global' | 'project'>('global')
  const [path, setPath] = useState('')
  const [applied, setApplied] = useState('')
  const [st, setSt] = useState<ScopeState | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const load = (p: string) =>
    api<ScopeState>('/api/scope' + (p ? '?path=' + encodeURIComponent(p) : ''))
      .then((s) => { setSt(s); setErr('') })
      .catch((e) => setErr(String(e.message || e)))

  useEffect(() => { void load(applied) }, [applied])

  const set = async (key: string, value: string) => {
    setBusy(true)
    try {
      const s = await mutate<ScopeState>('PUT', '/api/scope', { scope, path: applied, key, value })
      setSt(s); setErr('')
    } catch (e) {
      setErr(String((e as Error).message || e))
    } finally {
      setBusy(false)
    }
  }

  const needPath = scope === 'project' && !applied
  const cur = (r: Row) => (scope === 'global' ? r.global : r.project)

  return (
    <div>
      <h2>Switch scope</h2>
      <p className="muted">
        Each optimization is ON or OFF globally and per project. A project value beats the global one; unset inherits.
        A global <b>off</b> on a gated feature (shunt, audit, output delegation) is a machine veto a project cannot override.
      </p>
      <div style={{ display: 'flex', gap: 12, alignItems: 'center', flexWrap: 'wrap', margin: '12px 0' }}>
        <div role="group" aria-label="Scope">
          {(['global', 'project'] as const).map((s) => (
            <button key={s} aria-pressed={scope === s} onClick={() => setScope(s)} style={{ fontWeight: scope === s ? 700 : 400 }}>
              {s === 'global' ? 'Global (this machine)' : 'Project'}
            </button>
          ))}
        </div>
        <input
          aria-label="Project directory"
          placeholder="/path/to/repo (any directory inside it)"
          value={path}
          onChange={(e) => setPath(e.target.value)}
          onKeyDown={(e) => { if (e.key === 'Enter') setApplied(path.trim()) }}
          style={{ minWidth: 320 }}
        />
        <button onClick={() => setApplied(path.trim())}>Resolve</button>
      </div>
      {st && (
        <p className="muted">
          global: <code>{st.global_file}</code>
          {applied && (<> · project: <code>{st.project_file}</code>{st.project_dir ? '' : ' (will be created)'}</>)}
        </p>
      )}
      {needPath && <p className="muted">Enter a project directory to edit its scope.</p>}
      {err && <p role="alert" style={{ color: 'var(--bad, #f87171)' }}>{err}</p>}
      {st && (
        <table>
          <thead>
            <tr><th>Feature</th><th>Global</th><th>Project</th><th>Effective</th><th>Source</th><th>Set in {scope}</th></tr>
          </thead>
          <tbody>
            {st.switches.map((r) => (
              <tr key={r.key}>
                <td>{r.label}{r.class === 'gated' && <span className="muted" title="a global off is a machine veto"> (gated)</span>}</td>
                <td>{r.global}</td>
                <td>{applied ? r.project : '—'}</td>
                <td><b>{r.effective}</b>{r.default !== 'unset' && r.source === 'default' ? ' (default)' : ''}</td>
                <td title={r.why}>{r.why}</td>
                <td>
                  <select
                    aria-label={'set ' + r.label}
                    disabled={busy || needPath}
                    value={cur(r)}
                    onChange={(e) => void set(r.key, e.target.value)}
                  >
                    <option value="unset">unset (inherit)</option>
                    <option value="on">on</option>
                    <option value="off">off</option>
                  </select>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}
