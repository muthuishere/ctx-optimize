import { useEffect, useState } from 'react'
import { api, mutate } from '../api'
import type { CompressStats, StoreInfo } from '../types'

interface InputCompressState {
  text_on: boolean
  image_on: boolean
  audit_on: boolean
  lines: number
  bytes: number
  smart_test_run: boolean
  smart_diagnostics: boolean
  image_mode: string
  image_max_edge: number
  image_ocr_engine: string
  image_gray: boolean
}

function Toggle({ checked, disabled, onClick, label }: { checked: boolean; disabled?: boolean; onClick: () => void; label: string }) {
  return (
    <button
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={onClick}
      style={{
        width: 40,
        height: 22,
        padding: 2,
        borderRadius: 999,
        border: '1px solid ' + (checked ? 'var(--accent)' : 'var(--border2)'),
        background: checked ? 'var(--accent)' : 'var(--panel)',
        display: 'inline-flex',
        alignItems: 'center',
        justifyContent: checked ? 'flex-end' : 'flex-start',
        cursor: disabled ? 'wait' : 'pointer',
        transition: 'background 150ms ease, border-color 150ms ease',
      }}
    >
      <span style={{ width: 16, height: 16, borderRadius: '50%', background: checked ? '#052e12' : 'var(--muted)', display: 'block' }} />
    </button>
  )
}

export default function ImageSettings() {
  const [cfg, setCfg] = useState<InputCompressState | null>(null)
  const [stats, setStats] = useState<CompressStats | null>(null)
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState(false)
  const [err, setErr] = useState('')

  useEffect(() => {
    api<InputCompressState>('/api/input-compress').then(setCfg).catch((e) => setErr(String(e)))
    api<StoreInfo[]>('/api/stores')
      .then((list) => {
        if (list.length === 0) return
        return api<{ compress: CompressStats }>(`/api/usage?module=${encodeURIComponent(list[0].key)}`)
          .then((u) => setStats(u.compress))
      })
      .catch(() => {})
  }, [])

  const save = async (next: InputCompressState) => {
    setCfg(next)
    setBusy(true)
    setErr('')
    try {
      const updated = await mutate<InputCompressState>('PUT', '/api/input-compress', next)
      setCfg(updated)
      setSaved(true)
    } catch (e) {
      setErr(String(e))
    } finally {
      setBusy(false)
    }
  }

  if (!cfg) return null
  const im = stats?.images

  return (
    <div>
      <div className="card">
        <div className="card-title">
          <h3>Image Compression</h3>
          <Toggle checked={cfg.image_on} disabled={busy} onClick={() => void save({ ...cfg, image_on: !cfg.image_on })} label="Toggle image compression" />
          {saved && !busy && <span className="badge fresh">Saved</span>}
        </div>

        {!cfg.image_on ? (
          <p className="k" style={{ marginTop: 8 }}>Enable above to shrink or OCR-card images read by agents.</p>
        ) : (
          <div className="tablewrap">
            <table>
              <thead>
                <tr>
                  <th style={{ textAlign: 'left' }}>Setting</th>
                  <th style={{ textAlign: 'left' }}>Value</th>
                  <th style={{ textAlign: 'left' }}>Purpose</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <td><b>Mode</b></td>
                  <td>
                    <select value={cfg.image_mode} onChange={(e) => void save({ ...cfg, image_mode: e.target.value })}>
                      <option value="shrink">shrink</option>
                      <option value="ocr">ocr (text-first card)</option>
                      <option value="off">off</option>
                    </select>
                  </td>
                  <td className="k">Shrink pixels or redirect to text-first OCR card</td>
                </tr>
                <tr>
                  <td><b>Max edge</b></td>
                  <td>
                    <select value={cfg.image_max_edge} onChange={(e) => void save({ ...cfg, image_max_edge: Number(e.target.value) })}>
                      {Array.from(new Set([768, 1024, 1092, 1568, 2048, cfg.image_max_edge])).sort((a, b) => a - b).map((n) => <option key={n} value={n}>{n} px</option>)}
                    </select>
                  </td>
                  <td className="k">Maximum width/height when shrinking</td>
                </tr>
                {cfg.image_mode === 'ocr' && (
                  <tr>
                    <td><b>OCR engine</b></td>
                    <td>
                      <select value={cfg.image_ocr_engine} onChange={(e) => void save({ ...cfg, image_ocr_engine: e.target.value })}>
                        <option value="auto">auto (OS native)</option>
                        <option value="os">os</option>
                        <option value="command">command</option>
                      </select>
                    </td>
                    <td className="k">Apple Vision / Windows OCR / custom command</td>
                  </tr>
                )}
                <tr>
                  <td><b>Grayscale</b></td>
                  <td><Toggle checked={cfg.image_gray} disabled={busy} onClick={() => void save({ ...cfg, image_gray: !cfg.image_gray })} label="Grayscale" /></td>
                  <td className="k">Strip color channels on shrunk copies</td>
                </tr>
              </tbody>
            </table>
          </div>
        )}
        {err && <p className="err" style={{ marginTop: 10 }}>{err}</p>}
      </div>

      {cfg.image_on && im && (
        <div className="card">
          <div className="kicker">image stats</div>
          <div className="stat-grid">
            <div className="stat"><b>{im.count.toLocaleString()}</b><span>images</span></div>
            <div className="stat"><b>{im.tokens_before.toLocaleString()} → {im.tokens_after.toLocaleString()}</b><span>image tokens, estimated, not checked against what the model was billed</span></div>
            <div className="stat"><b>~{im.tokens_saved.toLocaleString()}</b><span>fewer tokens (estimate; none claimed for Gemini models)</span></div>
          </div>
        </div>
      )}
    </div>
  )
}
