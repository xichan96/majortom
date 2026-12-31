import { useState } from 'react'
import { Plus } from 'lucide-react'
import { t } from '../../i18n'
import type { ModelConfig, PermissionPreset } from '../../types'

// ---------- 小控件 ----------

export function Seg<T extends string>({ value, options, onChange }: {
  value: T
  options: { value: T; label: string }[]
  onChange: (v: T) => void
}) {
  return (
    <div className="seg">
      {options.map((o) => (
        <button type="button" key={o.value} className={o.value === value ? 'on' : ''} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  )
}

export function Switch({ on, onChange, label }: { on: boolean; onChange: (v: boolean) => void; label?: string }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      className={`switch${on ? ' on' : ''}`}
      onClick={() => onChange(!on)}
    />
  )
}

export function Field({ label, hint, children, badge }: {
  label: string; hint?: string; children: React.ReactNode; badge?: string
}) {
  return (
    <div className="field">
      <div className="field-head">
        <span className="field-label">{label}</span>
        {badge && <span className="badge-soft">{badge}</span>}
      </div>
      {children}
      {hint && <div className="field-hint">{hint}</div>}
    </div>
  )
}

// ---------- 自定义模型表 ----------

const blankModel = (): ModelConfig => ({ provider: 'openai', model: '' })

export function ModelsTable({ models, onChange }: { models: ModelConfig[]; onChange: (next: ModelConfig[]) => void }) {
  const update = (i: number, patch: Partial<ModelConfig>) => onChange(models.map((m, idx) => (idx === i ? { ...m, ...patch } : m)))
  return (
    <div className="tbl-wrap">
      <table className="tbl">
        <thead>
          <tr><th>provider</th><th>model</th><th>ctx</th><th>max out</th><th>{t('推理')}</th><th>{t('价格 $/1M')}</th><th className="ta-r" /></tr>
        </thead>
        <tbody>
          {models.length === 0 && (
            <tr><td colSpan={7} className="tbl-empty">{t('还没有自定义模型；未登记模型用默认 128k 上下文 / 16k 输出。')}</td></tr>
          )}
          {models.map((m, i) => (
            <tr key={i}>
              <td>
                <select className="input" value={m.provider} onChange={(e) => update(i, { provider: e.target.value })}>
                  <option value="openai">openai</option>
                  <option value="anthropic">anthropic</option>
                </select>
              </td>
              <td><input className="input mono" value={m.model} onChange={(e) => update(i, { model: e.target.value })} placeholder="model id" /></td>
              <td><input className="input mono" type="number" value={m.context_window ?? 0} onChange={(e) => update(i, { context_window: Number(e.target.value) || 0 })} /></td>
              <td><input className="input mono" type="number" value={m.max_output ?? 0} onChange={(e) => update(i, { max_output: Number(e.target.value) || 0 })} /></td>
              <td><input type="checkbox" checked={Boolean(m.reasoning)} onChange={(e) => update(i, { reasoning: e.target.checked })} /></td>
              <td>
                <div className="row">
                  <input className="input mono" type="number" step="0.01" value={m.input_price ?? 0} onChange={(e) => update(i, { input_price: Number(e.target.value) || 0 })} />
                  <span className="muted">/</span>
                  <input className="input mono" type="number" step="0.01" value={m.output_price ?? 0} onChange={(e) => update(i, { output_price: Number(e.target.value) || 0 })} />
                </div>
              </td>
              <td className="ta-r"><button type="button" className="btn btn-xs" onClick={() => onChange(models.filter((_, idx) => idx !== i))}>{t('删除')}</button></td>
            </tr>
          ))}
        </tbody>
      </table>
      <div className="row" style={{ marginTop: 8 }}>
        <button type="button" className="btn btn-sm" onClick={() => onChange([...models, blankModel()])}><Plus /> {t('添加模型')}</button>
      </div>
    </div>
  )
}

// ---------- 权限预设表 ----------

const PRESET_PROFILES = ['readonly', 'ask', 'auto', 'full']
const PRESET_MODES = ['', 'manual', 'auto']

const blankPreset = (): PermissionPreset => ({ name: '', profile: 'ask', approval_mode: 'manual' })

/**
 * PermissionPresetsTable 编辑具名权限预设（docs/designs/harness-borrowing.md §3.4）。
 * 列表是「生效预设表」（内置 + 配置覆盖），所以同名行就是覆盖内置预设，新行是追加。
 * 内置预设不可删除：删掉行只会清掉覆盖，内置值会回来。
 */
export function PermissionPresetsTable({ presets, onChange }: {
  presets: PermissionPreset[]; onChange: (next: PermissionPreset[]) => void
}) {
  const update = (i: number, patch: Partial<PermissionPreset>) =>
    onChange(presets.map((p, idx) => (idx === i ? { ...p, ...patch } : p)))
  return (
    <div className="tbl-wrap">
      <table className="tbl">
        <thead>
          <tr>
            <th>{t('名称')}</th><th>{t('权限画像')}</th><th>approval_mode</th><th>{t('显示名')}</th>
            <th>{t('说明')}</th><th>{t('需确认')}</th><th className="ta-r" />
          </tr>
        </thead>
        <tbody>
          {presets.length === 0 && (
            <tr><td colSpan={7} className="tbl-empty">{t('（还没有权限预设）')}</td></tr>
          )}
          {presets.map((p, i) => (
            <tr key={i}>
              <td><input className="input mono" value={p.name} placeholder="review" onChange={(e) => update(i, { name: e.target.value })} /></td>
              <td>
                <select className="input" value={p.profile} onChange={(e) => update(i, { profile: e.target.value })}>
                  {PRESET_PROFILES.map((v) => <option key={v} value={v}>{v}</option>)}
                </select>
              </td>
              <td>
                <select className="input" value={p.approval_mode || ''} onChange={(e) => update(i, { approval_mode: e.target.value })}>
                  {PRESET_MODES.map((v) => <option key={v} value={v}>{v || t('跟随')}</option>)}
                </select>
              </td>
              <td><input className="input" value={p.label || ''} onChange={(e) => update(i, { label: e.target.value })} /></td>
              <td><input className="input" value={p.description || ''} onChange={(e) => update(i, { description: e.target.value })} /></td>
              <td>
                <input type="checkbox" checked={Boolean(p.requires_confirmation)} onChange={(e) => update(i, { requires_confirmation: e.target.checked })} />
              </td>
              <td className="ta-r">
                <button type="button" className="btn btn-xs" onClick={() => onChange(presets.filter((_, idx) => idx !== i))}>{t('删除')}</button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <div className="row" style={{ marginTop: 8 }}>
        <button type="button" className="btn btn-sm" onClick={() => onChange([...presets, blankPreset()])}>
          <Plus /> {t('添加预设')}
        </button>
      </div>
    </div>
  )
}

// ---------- 键值表（别名 / 权限覆盖） ----------

export function KvTable({ rows, onChange, keyLabel, valueLabel, keyPlaceholder, valueOptions, addLabel }: {
  rows: Record<string, string>
  onChange: (next: Record<string, string>) => void
  keyLabel: string
  valueLabel: string
  keyPlaceholder: string
  valueOptions?: { value: string; label: string }[]
  addLabel: string
}) {
  const [draftKey, setDraftKey] = useState('')
  const [draftVal, setDraftVal] = useState(valueOptions?.[0]?.value || '')
  const entries = Object.entries(rows)
  const add = () => {
    const k = draftKey.trim()
    const v = draftVal.trim()
    if (!k || !v) return
    onChange({ ...rows, [k]: v })
    setDraftKey('')
  }
  return (
    <>
      <div className="tbl-wrap">
        <table className="tbl">
          <thead><tr><th>{keyLabel}</th><th>{valueLabel}</th><th className="ta-r" /></tr></thead>
          <tbody>
            {entries.length === 0 && <tr><td colSpan={3} className="tbl-empty">{t('（空）')}</td></tr>}
            {entries.map(([k, v]) => (
              <tr key={k}>
                <td className="mono">{k}</td>
                <td>
                  {valueOptions ? (
                    <select className="input" value={v} onChange={(e) => onChange({ ...rows, [k]: e.target.value })}>
                      {valueOptions.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
                    </select>
                  ) : <span className="mono">{v}</span>}
                </td>
                <td className="ta-r">
                  <button type="button" className="btn btn-xs" onClick={() => { const next = { ...rows }; delete next[k]; onChange(next) }}>{t('删除')}</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="row wrap" style={{ marginTop: 8 }}>
        <input className="input mono grow" value={draftKey} placeholder={keyPlaceholder} onChange={(e) => setDraftKey(e.target.value)} />
        {valueOptions ? (
          <select className="input" value={draftVal} onChange={(e) => setDraftVal(e.target.value)} style={{ maxWidth: 160 }}>
            {valueOptions.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
          </select>
        ) : (
          <input className="input mono grow" value={draftVal} placeholder={valueLabel} onChange={(e) => setDraftVal(e.target.value)} />
        )}
        <button type="button" className="btn btn-sm" disabled={!draftKey.trim() || !draftVal.trim()} onClick={add}><Plus /> {addLabel}</button>
      </div>
    </>
  )
}
