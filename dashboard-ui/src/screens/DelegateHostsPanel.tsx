import { useEffect, useState } from 'react'
import { api, mutate } from '../api'

interface ModelOption {
  id: string
  kind: string
  resolves_to?: string
  source: string
  cost_hint?: string
  tier?: string
  recommended?: boolean
}

interface RoleConfig {
  enabled: boolean
  model: string
  effort: string
  read_only?: boolean
  description?: string
  tools?: string[]
  prompt?: string
}

interface HostConfig {
  enabled: boolean
  subagent_model: string
  subagent_effort: string
  force_model: boolean
  install_agents: boolean
  install_hook: boolean
  warn_inverted_advisor: boolean
  fix_inverted_advisor?: boolean
  custom_models?: ModelOption[]
  provider_env?: Record<string, string>
  preferred_family_models?: Record<string, string>
  roles: Record<string, RoleConfig>
}

interface HostStatus {
  host: string
  installed: boolean
  main_model?: string
  main_effort?: string
  advisor_model?: string
  subagent_model?: string
  subagent_effort?: string
  force_model: boolean
  hook_installed: boolean
  managed_agents?: string[]
  user_agents?: string[]
  warnings?: string[]
  discovered_models?: ModelOption[]
  extra?: Record<string, string>
}

interface HostCaps {
  subagent_files: boolean
  subagent_env: boolean
  hooks: boolean
  skills: boolean
  family_models: boolean
  audit_logs: boolean
}

interface DelegateHostView {
  host: string
  info: { name: string; installed: boolean; config_path: string; agents_dir?: string }
  capabilities: HostCaps
  status: HostStatus
  config: HostConfig
  has_saved: boolean
}

interface ProviderTemplate {
  id: string
  label: string
  description: string
  env_keys: Record<string, string>
  sample_ids?: string[]
}

interface ChangeReport {
  host: string
  dry_run: boolean
  changed: boolean
  restart_required: boolean
  restart_reason?: string
  actions?: { target: string; op: string; summary: string }[]
}

const EFFORTS = ['low', 'medium', 'high']
const ROLE_ORDER = ['ctx-scout', 'ctx-builder', 'ctx-researcher', 'ctx-verifier']
const ROLE_LABELS: Record<string, string> = {
  'ctx-scout': 'Scout',
  'ctx-builder': 'Builder',
  'ctx-researcher': 'Researcher',
  'ctx-verifier': 'Verifier',
}
const DEFAULT_ROLE_DESCRIPTIONS: Record<string, string> = {
  'ctx-scout': 'Fast read-only search, symbol lookup & log compression',
  'ctx-builder': 'Bounded implementation, refactors & tests',
  'ctx-researcher': 'Parallel web & documentation research',
  'ctx-verifier': 'Independent adversarial diff & test verification',
}
const PROVIDER_ENV_KEYS = [
  'CLAUDE_CODE_USE_BEDROCK',
  'CLAUDE_CODE_USE_VERTEX',
  'ANTHROPIC_DEFAULT_OPUS_MODEL',
  'ANTHROPIC_DEFAULT_SONNET_MODEL',
  'ANTHROPIC_DEFAULT_HAIKU_MODEL',
]

function ModelSelect({
  value,
  onChange,
  recommended,
  available,
  custom,
}: {
  value: string
  onChange: (v: string) => void
  recommended: ModelOption[]
  available: ModelOption[]
  custom: ModelOption[]
}) {
  const recIds = new Set(recommended.map((m) => m.id))
  const custIds = new Set(custom.map((m) => m.id))
  const other = available.filter((m) => !recIds.has(m.id) && !custIds.has(m.id)).slice(0, 60)
  const known = new Set([...recIds, ...custIds, ...other.map((m) => m.id)])

  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} style={{ minWidth: 210 }}>
      {value && !known.has(value) && <option value={value}>{value} (current)</option>}
      {recommended.length > 0 && (
        <optgroup label="Recommended">
          {recommended.map((m) => (
            <option key={'r-' + m.id} value={m.id}>
              {m.id}{m.resolves_to ? ` → ${m.resolves_to}` : m.tier ? ` (${m.tier})` : ''}
            </option>
          ))}
        </optgroup>
      )}
      {custom.length > 0 && (
        <optgroup label="Custom / Bedrock">
          {custom.map((m) => (
            <option key={'c-' + m.id} value={m.id}>{m.id}</option>
          ))}
        </optgroup>
      )}
      {other.length > 0 && (
        <optgroup label="Available on this host">
          {other.map((m) => (
            <option key={'a-' + m.id} value={m.id}>
              {m.id}{m.tier ? ` (${m.tier})` : ''}
            </option>
          ))}
        </optgroup>
      )}
    </select>
  )
}

export default function DelegateHostsPanel({ initialHost }: { initialHost?: string }) {
  const [hosts, setHosts] = useState<DelegateHostView[]>([])
  const [templates, setTemplates] = useState<ProviderTemplate[]>([])
  const [activeHost, setActiveHost] = useState<string>(initialHost || 'claude')
  const [draft, setDraft] = useState<HostConfig | null>(null)
  const [showProviders, setShowProviders] = useState(false)
  const [customModelInput, setCustomModelInput] = useState('')
  const [newFamKey, setNewFamKey] = useState('')
  const [newFamVal, setNewFamVal] = useState('')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [report, setReport] = useState<ChangeReport | null>(null)

  const ensureRoles = (cfg: HostConfig, models: ModelOption[]): HostConfig => {
    const next = structuredClone(cfg)
    if (!next.roles) next.roles = {}
    const fallback = models.find((m) => m.recommended)?.id || models[0]?.id || 'sonnet'
    for (const r of ROLE_ORDER) {
      if (!next.roles[r]) {
        next.roles[r] = {
          enabled: true,
          model: fallback,
          effort: r === 'ctx-verifier' ? 'high' : r === 'ctx-builder' ? 'medium' : 'low',
          description: DEFAULT_ROLE_DESCRIPTIONS[r],
        }
      }
    }
    return next
  }

  const load = async (keepHost?: string) => {
    try {
      const data = await api<{ hosts: DelegateHostView[]; provider_templates: ProviderTemplate[] }>('/api/delegate-hosts')
      const installed = data.hosts.filter((h) => h.info.installed)
      const list = installed.length > 0 ? installed : data.hosts
      setHosts(list)
      setTemplates(data.provider_templates || [])
      const target = keepHost || (list.some((h) => h.host === activeHost) ? activeHost : list[0]?.host || 'claude')
      setActiveHost(target)
      const found = list.find((h) => h.host === target)
      if (found) setDraft(ensureRoles(found.config, found.status.discovered_models || []))
    } catch (e) {
      setErr(String(e))
    }
  }

  useEffect(() => {
    load(initialHost || undefined)
  }, [initialHost])

  const current = hosts.find((h) => h.host === activeHost)
  const availableModels: ModelOption[] = current?.status.discovered_models || []
  const recommendedModels = availableModels.filter((m) => m.recommended).slice(0, 12)
  const customModels = draft?.custom_models || []

  const selectHost = (name: string) => {
    setActiveHost(name)
    if (window.location.hash !== '#/delegate/' + name) {
      window.location.hash = '#/delegate/' + name
    }
    setReport(null)
    setErr('')
    const found = hosts.find((h) => h.host === name)
    if (found) setDraft(ensureRoles(found.config, found.status.discovered_models || []))
  }

  const commitDraft = async (next: HostConfig, persistNow = true) => {
    setDraft(next)
    if (!persistNow || !current) return
    setBusy('saving')
    setErr('')
    try {
      const rep = await mutate<ChangeReport>('PUT', '/api/delegate-hosts', {
        host: current.host,
        dry_run: false,
        config: next,
      })
      setReport(rep)
      // Refresh status silently without clobbering draft
      const data = await api<{ hosts: DelegateHostView[] }>('/api/delegate-hosts')
      const installed = data.hosts.filter((h) => h.info.installed)
      setHosts(installed.length > 0 ? installed : data.hosts)
    } catch (e) {
      setErr(String(e))
    } finally {
      setBusy('')
    }
  }

  const applyProviderTemplate = (tpl: ProviderTemplate) => {
    if (!draft) return
    const nextEnv = { ...(draft.provider_env || {}), ...tpl.env_keys }
    const existing = draft.custom_models || []
    const seen = new Set(existing.map((m) => m.id))
    const nextCustom = [...existing]
    for (const sid of tpl.sample_ids || []) {
      if (!seen.has(sid) && !['opus', 'sonnet', 'haiku', 'fable', 'inherit'].includes(sid)) {
        nextCustom.push({ id: sid, kind: 'exact', source: tpl.id })
        seen.add(sid)
      }
    }
    void commitDraft({ ...draft, provider_env: nextEnv, custom_models: nextCustom })
  }

  const addCustomModel = () => {
    if (!draft || !customModelInput.trim()) return
    const id = customModelInput.trim()
    const list = draft.custom_models || []
    if (!list.some((m) => m.id === id)) {
      void commitDraft({ ...draft, custom_models: [...list, { id, kind: 'exact', source: 'custom' }] })
    }
    setCustomModelInput('')
  }

  const removeCustomModel = (id: string) => {
    if (!draft) return
    void commitDraft({ ...draft, custom_models: (draft.custom_models || []).filter((m) => m.id !== id) })
  }

  const runApply = async (dryRun: boolean) => {
    if (!draft || !current) return
    setBusy(dryRun ? 'preview' : 'apply')
    setErr('')
    try {
      const rep = await mutate<ChangeReport>('PUT', '/api/delegate-hosts', {
        host: current.host,
        dry_run: dryRun,
        config: draft,
      })
      setReport(rep)
      if (!dryRun) await load(current.host)
    } catch (e) {
      setErr(String(e))
    } finally {
      setBusy('')
    }
  }

  const runRemove = async () => {
    if (!current) return
    setBusy('remove')
    setErr('')
    try {
      const rep = await mutate<ChangeReport>('DELETE', '/api/delegate-hosts', {
        host: current.host,
        dry_run: false,
      })
      setReport(rep)
      await load(current.host)
    } catch (e) {
      setErr(String(e))
    } finally {
      setBusy('')
    }
  }

  if (!current || !draft) return null

  const roleKeys = [
    ...ROLE_ORDER.filter((r) => draft.roles[r]),
    ...Object.keys(draft.roles).filter((r) => !ROLE_ORDER.includes(r)).sort(),
  ]

  const isRoutingOn = current.status.hook_installed || (current.status.managed_agents && current.status.managed_agents.length > 0)

  const toggleRouting = async () => {
    if (isRoutingOn) {
      await runRemove()
    } else {
      await runApply(false)
    }
  }

  return (
    <div>
      {/* Top host bar */}
      <div className="card">
        <div className="card-title">
          <h3>Subagent Routing</h3>
          <button
            role="switch"
            aria-checked={!!isRoutingOn}
            aria-label={`Toggle routing for ${current.host}`}
            disabled={!!busy}
            onClick={toggleRouting}
            title={isRoutingOn ? 'Routing active (click to turn off)' : 'Routing inactive (click to turn on)'}
            style={{
              width: 40,
              height: 22,
              padding: 2,
              borderRadius: 999,
              border: '1px solid ' + (isRoutingOn ? 'var(--accent)' : 'var(--border2)'),
              background: isRoutingOn ? 'var(--accent)' : 'var(--panel)',
              display: 'inline-flex',
              alignItems: 'center',
              justifyContent: isRoutingOn ? 'flex-end' : 'flex-start',
              cursor: busy ? 'wait' : 'pointer',
              transition: 'background 150ms ease, border-color 150ms ease',
            }}
          >
            <span
              style={{
                width: 16,
                height: 16,
                borderRadius: '50%',
                background: isRoutingOn ? '#052e12' : 'var(--muted)',
                display: 'block',
              }}
            />
          </button>
          {report && !busy && (
            <span className={'badge ' + (report.restart_required ? 'stale' : 'fresh')}>
              {report.restart_required ? 'Saved · restart session' : 'Saved'}
            </span>
          )}
          <span className="grow" />
          {hosts.map((h) => {
            const on = h.status.hook_installed || (h.status.managed_agents && h.status.managed_agents.length > 0)
            const active = h.host === activeHost
            return (
              <button
                key={h.host}
                onClick={() => selectHost(h.host)}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 7,
                  borderColor: active ? 'var(--accent)' : undefined,
                  color: active ? 'var(--text)' : undefined,
                }}
              >
                <span
                  style={{
                    width: 8,
                    height: 8,
                    borderRadius: '50%',
                    background: on ? 'var(--accent)' : 'var(--border2)',
                    boxShadow: on ? '0 0 6px var(--accent)' : 'none',
                  }}
                />
                {h.host}
              </button>
            )
          })}
        </div>

        {!isRoutingOn && (
          <p className="k" style={{ marginTop: 8 }}>
            Enable above to configure routing for <b className="mono">{current.host}</b>.
          </p>
        )}

        {isRoutingOn && current.status.warnings && current.status.warnings.length > 0 && (
          <div style={{ marginBottom: 14, display: 'flex', flexDirection: 'column', gap: 6 }}>
            {current.status.warnings.map((w, i) => (
              <div key={i} className="badge stale" style={{ justifyContent: 'flex-start', padding: '6px 10px' }}>
                {w}
              </div>
            ))}
          </div>
        )}

        {/* Clean unified role table — shown ONLY when routing is ON AND host natively supports per-role subagent files */}
        {isRoutingOn && current.capabilities.subagent_files && (
        <div className="tablewrap">
          <table>
            <thead>
              <tr>
                <th style={{ textAlign: 'left', paddingRight: 16 }}>Role</th>
                <th style={{ textAlign: 'left' }}>On</th>
                <th style={{ textAlign: 'left' }}>Model</th>
                <th style={{ textAlign: 'left' }}>Effort</th>
                <th style={{ textAlign: 'left' }}>Purpose</th>
              </tr>
            </thead>
            <tbody>
              {current.capabilities.subagent_env && (
                <tr>
                  <td style={{ paddingRight: 16, whiteSpace: 'nowrap' }}><b>Default</b> <span className="k mono">(untyped)</span></td>
                  <td><input type="checkbox" checked={true} disabled /></td>
                  <td>
                    <ModelSelect
                      value={draft.subagent_model}
                      onChange={(v) => void commitDraft({ ...draft, subagent_model: v })}
                      recommended={recommendedModels}
                      available={availableModels}
                      custom={customModels}
                    />
                  </td>
                  <td>
                    <select
                      value={draft.subagent_effort}
                      onChange={(e) => void commitDraft({ ...draft, subagent_effort: e.target.value })}
                    >
                      {EFFORTS.map((ef) => <option key={ef} value={ef}>{ef}</option>)}
                    </select>
                  </td>
                  <td className="k">Fallback when a subagent omits a model</td>
                </tr>
              )}
              {roleKeys.map((name) => {
                const rc = draft.roles[name]
                return (
                  <tr key={name} style={{ opacity: rc.enabled ? 1 : 0.45 }}>
                    <td style={{ paddingRight: 16, whiteSpace: 'nowrap' }}>
                      <b>{ROLE_LABELS[name] || name}</b>{' '}
                      <span className="k mono">{name}</span>
                    </td>
                    <td>
                      <input
                        type="checkbox"
                        checked={rc.enabled}
                        onChange={(e) => void commitDraft({
                          ...draft,
                          roles: { ...draft.roles, [name]: { ...rc, enabled: e.target.checked } },
                        })}
                      />
                    </td>
                    <td style={{ pointerEvents: rc.enabled ? 'auto' : 'none' }}>
                      <ModelSelect
                        value={rc.model}
                        onChange={(v) => void commitDraft({
                          ...draft,
                          roles: { ...draft.roles, [name]: { ...rc, model: v } },
                        })}
                        recommended={recommendedModels}
                        available={availableModels}
                        custom={customModels}
                      />
                    </td>
                    <td>
                      <select
                        disabled={!rc.enabled}
                        value={rc.effort}
                        onChange={(e) => void commitDraft({
                          ...draft,
                          roles: { ...draft.roles, [name]: { ...rc, effort: e.target.value } },
                        })}
                      >
                        {EFFORTS.map((ef) => <option key={ef} value={ef}>{ef}</option>)}
                      </select>
                    </td>
                    <td className="k">{DEFAULT_ROLE_DESCRIPTIONS[name] || rc.description}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
        )}

        {/* Devin-native controls: shown ONLY when routing is ON */}
        {isRoutingOn && !current.capabilities.subagent_files && current.capabilities.family_models && (
          <div>
            <p className="k" style={{ marginBottom: 10 }}>
              Devin manages its own internal planner/executor (no per-role agent files). Configure family model defaults and the <span className="mono">--host devin</span> SessionStart hook here:
            </p>
            <div className="tablewrap">
              <table>
                <thead>
                  <tr>
                    <th>Model Family</th>
                    <th>Selected Model</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  {Object.entries(draft.preferred_family_models || {}).map(([fam, mod]) => (
                    <tr key={fam}>
                      <td className="mono"><b>{fam}</b></td>
                      <td>
                        <ModelSelect
                          value={mod}
                          onChange={(v) => void commitDraft({
                            ...draft,
                            preferred_family_models: { ...(draft.preferred_family_models || {}), [fam]: v },
                          })}
                          recommended={recommendedModels}
                          available={availableModels}
                          custom={customModels}
                        />
                      </td>
                      <td>
                        <button onClick={() => {
                          const next = { ...(draft.preferred_family_models || {}) }
                          delete next[fam]
                          void commitDraft({ ...draft, preferred_family_models: next })
                        }}>Remove</button>
                      </td>
                    </tr>
                  ))}
                  <tr>
                    <td>
                      <input
                        type="text"
                        className="mono"
                        placeholder="family (e.g. gpt-6-sol)"
                        value={newFamKey}
                        onChange={(e) => setNewFamKey(e.target.value)}
                      />
                    </td>
                    <td>
                      <ModelSelect
                        value={newFamVal}
                        onChange={setNewFamVal}
                        recommended={recommendedModels}
                        available={availableModels}
                        custom={customModels}
                      />
                    </td>
                    <td>
                      <button onClick={() => {
                        if (!newFamKey.trim() || !newFamVal.trim()) return
                        void commitDraft({
                          ...draft,
                          preferred_family_models: { ...(draft.preferred_family_models || {}), [newFamKey.trim()]: newFamVal.trim() },
                        })
                        setNewFamKey('')
                        setNewFamVal('')
                      }}>+ Add</button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        )}

        {err && <p className="err" style={{ marginTop: 10 }}>{err}</p>}
        {isRoutingOn && (
          <div className="row" style={{ marginTop: 10 }}>
            <span className="grow" />
            <a
              href="#"
              className="k"
              style={{ fontSize: 12, textDecoration: 'none' }}
              onClick={(e) => { e.preventDefault(); setShowProviders((v) => !v) }}
            >
              {showProviders ? 'Hide custom / Bedrock' : '+ Custom / Bedrock'}
            </a>
          </div>
        )}
      </div>

      {/* Outside drawer: Providers (AWS Bedrock / Vertex), Custom Models, and Advanced options */}
      {isRoutingOn && showProviders && (
        <div className="card">
          <div className="card-title">
            <h3>Provider &amp; Custom Models</h3>
            <span className="k">Add AWS Bedrock ARNs, Vertex IDs, or any custom model — they appear in every dropdown above.</span>
          </div>

          <div className="row" style={{ marginBottom: 12 }}>
            <input
              type="text"
              className="mono"
              style={{ minWidth: 320 }}
              placeholder="e.g. us.anthropic.claude-sonnet-4-6-v1:0 or claude-sonnet-6"
              value={customModelInput}
              onChange={(e) => setCustomModelInput(e.target.value)}
            />
            <button onClick={addCustomModel}>+ Add Model</button>
          </div>

          {customModels.length > 0 && (
            <div className="row" style={{ marginBottom: 14 }}>
              {customModels.map((m) => (
                <span key={m.id} className="chip">
                  <b className="mono">{m.id}</b>
                  <button
                    style={{ marginLeft: 6, padding: '0 5px', fontSize: 11 }}
                    onClick={() => removeCustomModel(m.id)}
                  >
                    ×
                  </button>
                </span>
              ))}
            </div>
          )}

          {current.capabilities.subagent_env && (
            <>
              <div className="kicker" style={{ marginTop: 10 }}>provider alias mapping (bedrock / vertex)</div>
              <div className="row" style={{ margin: '8px 0 12px' }}>
                {templates.map((tpl) => (
                  <button key={tpl.id} onClick={() => applyProviderTemplate(tpl)} title={tpl.description}>
                    {tpl.label}
                  </button>
                ))}
              </div>
              <div className="tablewrap">
                <table>
                  <thead>
                    <tr><th>Env Variable</th><th>Value</th></tr>
                  </thead>
                  <tbody>
                    {PROVIDER_ENV_KEYS.map((k) => (
                      <tr key={k}>
                        <td className="mono">{k}</td>
                        <td>
                          <input
                            type="text"
                            className="mono"
                            style={{ width: '100%' }}
                            value={draft.provider_env?.[k] || ''}
                            placeholder={k.includes('USE_') ? '1 (optional)' : 'Bedrock ARN / inference profile / model ID'}
                            onChange={(e) => {
                              const next = { ...(draft.provider_env || {}) }
                              if (e.target.value.trim() === '') delete next[k]
                              else next[k] = e.target.value.trim()
                              setDraft({ ...draft, provider_env: next })
                            }}
                            onBlur={() => void commitDraft(draft)}
                          />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              <div className="row" style={{ marginTop: 12 }}>
                <label className="row" style={{ gap: 6 }}>
                  <input
                    type="checkbox"
                    checked={draft.force_model}
                    onChange={(e) => void commitDraft({ ...draft, force_model: e.target.checked })}
                  />
                  <span className="k">Force single model for all subagents (CLAUDE_CODE_SUBAGENT_MODEL_FORCE)</span>
                </label>
              </div>
            </>
          )}
        </div>
      )}
    </div>
  )
}
