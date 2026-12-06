import { useEffect, useState } from 'react'
import { api, mutate } from '../api'
import type { StoreInfo } from '../types'
import CompressPanel from './CompressPanel'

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

export default function Compression() {
  const [cfg, setCfg] = useState<InputCompressState | null>(null)
  const [selected, setSelected] = useState('')
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState(false)
  const [err, setErr] = useState('')

  useEffect(() => {
    api<InputCompressState>('/api/input-compress').then(setCfg).catch((e) => setErr(String(e)))
    api<StoreInfo[]>('/api/stores').then((list) => { if (list.length > 0) setSelected(list[0].key) }).catch(() => {})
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

  return (
    <div>
      <div className="card">
        <div className="card-title">
          <h3>Text Compression</h3>
          <Toggle checked={cfg.text_on} disabled={busy} onClick={() => void save({ ...cfg, text_on: !cfg.text_on })} label="Toggle text compression" />
          {saved && !busy && <span className="badge fresh">Saved</span>}
        </div>

        {!cfg.text_on ? (
          <p className="k" style={{ marginTop: 8 }}>Enable above to compress large command outputs.</p>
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
                  <td><b>Max lines</b></td>
                  <td>
                    <select value={cfg.lines} onChange={(e) => void save({ ...cfg, lines: Number(e.target.value) })}>
                      {Array.from(new Set([25, 40, 60, 100, 150, 250, cfg.lines])).sort((a, b) => a - b).map((n) => <option key={n} value={n}>{n} lines</option>)}
                    </select>
                  </td>
                  <td className="k">Threshold before output is compressed</td>
                </tr>
                <tr>
                  <td><b>Max bytes</b></td>
                  <td>
                    <select value={cfg.bytes} onChange={(e) => void save({ ...cfg, bytes: Number(e.target.value) })}>
                      {[4096, 8192, 16384, 32768].map((n) => <option key={n} value={n}>{n / 1024} KB</option>)}
                    </select>
                  </td>
                  <td className="k">Byte threshold for inline preview</td>
                </tr>
                <tr>
                  <td><b>Smart test preview</b></td>
                  <td><Toggle checked={cfg.smart_test_run} disabled={busy} onClick={() => void save({ ...cfg, smart_test_run: !cfg.smart_test_run })} label="Smart test preview" /></td>
                  <td className="k">Keep failures and summary lines first</td>
                </tr>
                <tr>
                  <td><b>Audit metrics</b></td>
                  <td><Toggle checked={cfg.audit_on} disabled={busy} onClick={() => void save({ ...cfg, audit_on: !cfg.audit_on })} label="Audit metrics" /></td>
                  <td className="k">Record token savings for stats below</td>
                </tr>
              </tbody>
            </table>
          </div>
        )}
        {err && <p className="err" style={{ marginTop: 10 }}>{err}</p>}
      </div>
      {cfg.text_on && selected && <CompressPanel moduleKey={selected} />}
    </div>
  )
}
