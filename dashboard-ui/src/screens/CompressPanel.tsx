import { useEffect, useState } from 'react'
import { api } from '../api'
import type { CompressStats } from '../types'

// CompressPanel shows the compression numbers (ADR 2026-11-27-session-stats):
// what the PostToolUse hooks replaced, what the model was shown, and how often
// a preview was recovered. The numbers are global, so they are read through
// one store's usage endpoint.
function bytes(n: number): string {
  if (n < 0) return '-' + bytes(-n)
  if (n >= 1 << 20) return (n / (1 << 20)).toFixed(1) + ' MB'
  if (n >= 1 << 10) return (n / (1 << 10)).toFixed(1) + ' KB'
  return n + ' B'
}

export default function CompressPanel({ moduleKey }: { moduleKey: string }) {
  const [c, setC] = useState<CompressStats | null>(null)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    let live = true
    api<{ compress: CompressStats }>(`/api/usage?module=${encodeURIComponent(moduleKey)}`)
      .then((j) => { if (live) setC(j.compress) })
      .catch((e) => { if (live) setErr(String(e?.message || e)) })
    return () => { live = false }
  }, [moduleKey])

  if (err) return <div className="card"><div className="err">{err}</div></div>
  if (!c) return null
  const im = c.images
  const imgBlock = im && (
    <p className="k">
      images {im.count} ({Object.entries(im.reasons).map(([r, n]) => `${r} ${n}`).join(' · ')}) · image tokens, estimated, not checked against what the model was billed: {im.tokens_before.toLocaleString()} → {im.tokens_after.toLocaleString()} (~{im.tokens_saved.toLocaleString()} fewer; no saving claimed for Gemini models)
      {im.unmarked && <span><br />{im.unmarked.count.toLocaleString()} image row(s) where we cannot tell whether the model read them: not in that estimate</span>}
      {im.recent.slice(-3).map((r, i) => <span key={i}><br />{r.host} {r.reason} {r.from} → {r.to} · {r.tokens_before} → {r.tokens_after} tokens</span>)}
    </p>
  )
  const auditOff = c.audit === 'off'
  const auditNote = auditOff && (
    <p className="k"><b>Audit is off.</b> No numbers are being collected{c.decisions > 0 ? '; what is shown was recorded earlier' : ''}. Turn it on: <code>ctx-optimize config input-compress audit on</code></p>
  )
  if (c.decisions === 0 && c.recoveries === 0) {
    return (
      <div className="card">
        <div className="kicker">compression</div>
        {auditNote}
        <p className="k">{auditOff ? 'No rows recorded.' : 'No compression decisions yet.'} Large command output shows up here once the PostToolUse hook is installed.</p>
        {imgBlock}
      </div>
    )
  }
  const reasons = Object.entries(c.passthrough_reasons || {}).sort((a, b) => b[1] - a[1])
  return (
    <div className="card">
      <div className="kicker">compression</div>
      {auditNote}
      <div className="stat-grid">
        <div className="stat"><b>{c.decisions.toLocaleString()}</b><span>decisions</span></div>
        <div className="stat"><b>{c.compressed.toLocaleString()}</b><span>compressed</span></div>
        <div className="stat"><b>{bytes(c.bytes_shown)} → {bytes(c.bytes_out)}</b><span>shown → out (model-read)</span></div>
        <div className="stat"><b>{bytes(c.bytes_gross)}</b><span>saved, gross</span></div>
        <div className="stat"><b>{bytes(c.bytes_read_back)}</b><span>read back</span></div>
        <div className="stat"><b>{bytes(c.bytes_saved)}</b><span>{c.gross_only ? 'saved (some read-backs unattributed)' : 'saved, net'}</span></div>
        <div className="stat"><b>~{c.est_tokens_saved.toLocaleString()}</b><span>tokens (bytes/4, est.)</span></div>
        <div className="stat"><b>{c.recoveries.toLocaleString()}</b><span>recoveries</span></div>
      </div>
      {!!c.script_internal && (
        <p className="k">{c.script_internal.toLocaleString()} result(s) were read by a script: left untouched, not counted.</p>
      )}
      {c.unmarked && (
        <p className="k">rows where we cannot tell whether the model read them: {c.unmarked.decisions.toLocaleString()} decisions, {c.unmarked.compressed.toLocaleString()} compressed, {bytes(c.unmarked.bytes_shown)} → {bytes(c.unmarked.bytes_out)} (not counted)</p>
      )}
      {reasons.length > 0 && (
        <p className="k">passthrough: {reasons.map(([r, n]) => `${r} ${n}`).join(' · ')}</p>
      )}
      {imgBlock}
    </div>
  )
}
