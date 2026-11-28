import { useEffect, useState } from 'react'
import { api } from '../api'
import type { CompressStats } from '../types'

// CompressPanel shows the compression numbers (ADR 2026-11-27-session-stats):
// what the PostToolUse hooks replaced, what the model was shown, and how often
// a preview was recovered. The numbers are global, so they are read through
// one store's usage endpoint.
function bytes(n: number): string {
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
      images {im.count} ({Object.entries(im.reasons).map(([r, n]) => `${r} ${n}`).join(' · ')}) · est. tokens {im.tokens_before.toLocaleString()} → {im.tokens_after.toLocaleString()} (saved ~{im.tokens_saved.toLocaleString()})
      {im.recent.slice(-3).map((r, i) => <span key={i}><br />{r.host} {r.reason} {r.from} → {r.to} · {r.tokens_before} → {r.tokens_after} tokens</span>)}
    </p>
  )
  if (c.decisions === 0 && c.recoveries === 0) {
    return (
      <div className="card">
        <div className="kicker">compression</div>
        <p className="k">No compression decisions yet. Large command output shows up here once the PostToolUse hook is installed.</p>
        {imgBlock}
      </div>
    )
  }
  const reasons = Object.entries(c.passthrough_reasons || {}).sort((a, b) => b[1] - a[1])
  return (
    <div className="card">
      <div className="kicker">compression</div>
      <div className="stat-grid">
        <div className="stat"><b>{c.decisions.toLocaleString()}</b><span>decisions</span></div>
        <div className="stat"><b>{c.compressed.toLocaleString()}</b><span>compressed</span></div>
        <div className="stat"><b>{bytes(c.bytes_shown)} → {bytes(c.bytes_out)}</b><span>shown → out</span></div>
        <div className="stat"><b>{bytes(c.bytes_saved)}</b><span>saved</span></div>
        <div className="stat"><b>~{c.est_tokens_saved.toLocaleString()}</b><span>tokens (bytes/4, est.)</span></div>
        <div className="stat"><b>{c.recoveries.toLocaleString()}</b><span>recoveries</span></div>
      </div>
      {reasons.length > 0 && (
        <p className="k">passthrough: {reasons.map(([r, n]) => `${r} ${n}`).join(' · ')}</p>
      )}
      {imgBlock}
    </div>
  )
}
