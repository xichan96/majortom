import { useEffect, useMemo, useRef, useState } from 'react'
import { Plus, Search } from 'lucide-react'
import { deleteRole, fetchSkillTargets, saveRole, testConnection, uploadSkill } from '../../api'
import { LANG_OPTIONS as I18N_LANGS, t } from '../../i18n'
import { FileIcon, FolderIcon } from '../FileIcon'
import { FileBrowser } from '../files/FileBrowser'
import type {
  HookConfig, MCPServerConfig, ModelConfig, RoleDraft, RoleEntry, SettingsPayload, SettingsSnapshot,
  SkillInstallTarget,
} from '../../types'
import { Field, KvTable, ModelsTable, PermissionPresetsTable, Seg, Switch } from './controls'

export interface SectionCtx {
  draft: SettingsPayload
  snapshot: SettingsSnapshot
  set: <K extends keyof SettingsPayload>(key: K, value: SettingsPayload[K]) => void
  onCommand: (text: string) => void
  toast: (text: string, error?: boolean) => void
  /** 角色保存 / 删除后：用新快照刷新（不动草稿里的其它修改）。 */
  onSnapshot: (s: SettingsSnapshot) => void
  reload: () => Promise<void>
}

const PERMISSION_OPTIONS = [
  { value: 'readonly', label: 'readonly' },
  { value: 'ask', label: 'ask' },
  { value: 'auto', label: 'auto' },
  { value: 'full', label: 'full' },
]

// ---------- 模型与 LLM ----------

export function LlmSection({ ctx }: { ctx: SectionCtx }) {
  const { draft, set, toast, snapshot } = ctx
  const [apiKeyInput, setApiKeyInput] = useState('')
  const [showKey, setShowKey] = useState(false)
  const [testing, setTesting] = useState(false)
  // Remember the last non-off level so toggling the switch back on restores it.
  const [lastEffort, setLastEffort] = useState(() => (draft.reasoning_effort && draft.reasoning_effort !== 'off' ? draft.reasoning_effort : ''))
  const thinkingOn = draft.reasoning_effort !== 'off'
  const toggleThinking = (on: boolean) => {
    if (on) {
      set('reasoning_effort', lastEffort)
      return
    }
    if (draft.reasoning_effort !== 'off') setLastEffort(draft.reasoning_effort)
    set('reasoning_effort', 'off')
  }

  const modelOptions = useMemo(() => {
    const seen = new Set<string>()
    const out: { value: string; label: string }[] = []
    const add = (provider: string, id: string, tag?: string) => {
      const key = `${provider}/${id}`
      if (!id || seen.has(key)) return
      seen.add(key)
      out.push({ value: id, label: `${id} — ${provider}${tag ? `（${tag}）` : ''}` })
    }
    if (draft.model) add(draft.provider, draft.model, t('当前'))
    for (const m of draft.models) add(m.provider || draft.provider, m.model, t('自定义'))
    for (const [alias, target] of Object.entries(draft.model_aliases)) {
      const [p, id] = target.includes('/') ? target.split('/', 2) : [draft.provider, target]
      if (id) add(p, id, `${t('别名')} ${alias}`)
    }
    return out
  }, [draft.provider, draft.model, draft.models, draft.model_aliases])

  const runTest = async () => {
    setTesting(true)
    try {
      const res = await testConnection({
        provider: draft.provider, base_url: draft.base_url, api_key: apiKeyInput, model: draft.model,
      })
      toast(res.message, !res.ok)
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), true)
    } finally {
      setTesting(false)
    }
  }

  return (
    <>
      <div className="set-head">
        <h2>{t('模型与 LLM')}</h2>
        <p className="set-sub">{t('对应 config.toml 顶层键。保存后写入 {path}（0600），当前会话立即切换模型。', { path: snapshot.config_path })}</p>
      </div>

      <div className="status-strip">
        <span className="dot-on" />
        <strong>{draft.provider} / {draft.model || t('（未设置）')}</strong>
        <span className="sep">·</span><span>ctx {draft.context_window > 0 ? draft.context_window : t('跟随模型')}</span>
        <span className="sep">·</span><span>max out {draft.max_tokens > 0 ? draft.max_tokens : t('跟随模型')}</span>
        <span className="sep">·</span><span>{thinkingOn ? t('思考 {level}', { level: draft.reasoning_effort || t('默认') }) : t('思考 关闭')}</span>
        <span className="sep">·</span><span>{draft.api_key_set ? t('key {mask}', { mask: draft.api_key_mask }) : t('key 未配置')}</span>
      </div>

      <div className="panel">
        <div className="panel-title">{t('连接')}</div>
        <div className="grid-2">
          <Field label="Provider" hint={t('决定协议与 base_url 默认值（chat/completions 或 messages）。')}>
            <Seg
              value={draft.provider}
              options={[{ value: 'openai', label: t('OpenAI 兼容') }, { value: 'anthropic', label: 'Anthropic' }]}
              onChange={(v) => set('provider', v)}
            />
          </Field>
          <Field label="Base URL" hint="Ollama：http://127.0.0.1:11434/v1">
            <input className="input mono" value={draft.base_url} onChange={(e) => set('base_url', e.target.value)} />
          </Field>
        </div>
        <Field
          label="API Key"
          badge={draft.api_key_set ? t('已配置') : t('未配置')}
          hint={`${t('留空回退环境变量 MAJORTOM_API_KEY / OPENAI_API_KEY{extra}。界面不回传明文，只回显掩码；填写后保存才会替换。', { extra: draft.api_key_env_fallback ? t('（当前已由环境变量提供）') : '' })}`}
        >
          <div className="row wrap">
            {draft.api_key_set && !apiKeyInput && (
              <input className="input mono grow" type={showKey ? 'text' : 'password'} value={draft.api_key_mask} readOnly />
            )}
            <input
              className="input mono grow"
              type={showKey ? 'text' : 'password'}
              placeholder={draft.api_key_set ? t('输入新 key 以替换（留空保持不变）') : 'sk-…'}
              value={apiKeyInput}
              onChange={(e) => {
                setApiKeyInput(e.target.value)
                if (e.target.value.trim()) set('api_key', e.target.value)
                else set('api_key', '')
              }}
            />
            <button type="button" className="btn btn-sm" onClick={() => setShowKey((v) => !v)}>{showKey ? t('隐藏') : t('显示')}</button>
          </div>
        </Field>
      </div>

      <div className="panel">
        <div className="panel-title">{t('默认模型')}</div>
        <div className="row wrap">
          <select className="input grow" value={draft.model} onChange={(e) => set('model', e.target.value)}>
            {!modelOptions.some((o) => o.value === draft.model) && <option value={draft.model}>{draft.model || t('（未设置）')}</option>}
            {modelOptions.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
          </select>
          <input
            className="input mono" style={{ maxWidth: 220 }} placeholder={t('或直接输入 model id')}
            value={draft.model} onChange={(e) => set('model', e.target.value)}
          />
        </div>
        <div className="field-hint" style={{ marginTop: 6 }}>
          {t('列表来源：[[models]] 自定义 → model_aliases → 当前模型；provier 的 /models 动态发现缓存在后端。')}
        </div>

        <div className="switch-row" style={{ marginTop: 12 }}>
          <div className="txt">
            <b>{t('思考模式 reasoning_effort')}</b>
            <span>
              {thinkingOn
                ? t('开启：按下方档位发送思考参数；「默认」留空交给服务端（部分网关默认开启隐藏思考）。')
                : t('关闭：保存后请求发送 thinking disabled，不产生隐藏思考，响应更快、更省 token。')}
            </span>
          </div>
          <Switch on={thinkingOn} onChange={toggleThinking} label={t('思考模式')} />
        </div>
        {thinkingOn && (
          <div className="field" style={{ marginTop: 10 }}>
            <div className="field-head">
              <span className="field-label">{t('推理强度档位')}</span>
            </div>
            <Seg
              value={draft.reasoning_effort}
              options={[
                { value: '', label: t('默认') }, { value: 'low', label: 'low' },
                { value: 'medium', label: 'medium' }, { value: 'high', label: 'high' }, { value: 'xhigh', label: 'xhigh' },
              ]}
              onChange={(v) => { setLastEffort(v); set('reasoning_effort', v) }}
            />
            <div className="field-hint">
              {t('low/medium/high/xhigh 会发送 thinking enabled + budget_tokens；部分网关忽略 budget_tokens，此时效果与「默认」接近。')}
            </div>
          </div>
        )}

        <div className="switch-row" style={{ marginTop: 12 }}>
          <div className="txt">
            <b>{t('展示思考过程 show_thinking')}</b>
            <span>
              {t('开启：把模型的思考流以折叠的 thinking 块展示；关闭只是不展示，思考文本仍随消息保存并进入搜索索引。自动化/后台会话始终不展示。')}
            </span>
          </div>
          <Switch on={draft.show_thinking !== false} onChange={(v) => set('show_thinking', v)} label="show_thinking" />
        </div>

        <details className="adv">
          <summary>{t('高级：上下文窗口与输出预算')}</summary>
          <div className="grid-2" style={{ marginTop: 10 }}>
            <Field label="context_window" badge={t('0 = 跟随模型')}>
              <input className="input mono" type="number" value={draft.context_window} onChange={(e) => set('context_window', Number(e.target.value) || 0)} />
            </Field>
            <Field label="max_tokens" hint={t('0 = 使用模型元数据默认值。推理模型可调大到 32768。')}>
              <input className="input mono" type="number" value={draft.max_tokens} onChange={(e) => set('max_tokens', Number(e.target.value) || 0)} />
            </Field>
            <Field label="reserve_tokens" hint={t('压缩阈值 = ctx − reserve_tokens。')}>
              <input className="input mono" type="number" value={draft.reserve_tokens} onChange={(e) => set('reserve_tokens', Number(e.target.value) || 0)} />
            </Field>
            <Field label="max_steps" hint={t('0 = 单轮不限步数（改动需重启）。')}>
              <input className="input mono" type="number" value={draft.max_steps} onChange={(e) => set('max_steps', Number(e.target.value) || 0)} />
            </Field>
          </div>
        </details>
      </div>

      <div className="panel">
        <div className="panel-head">
          <div className="panel-title grow">{t('自定义模型（[[models]]）')}</div>
        </div>
        <ModelsTable models={draft.models} onChange={(next: ModelConfig[]) => set('models', next)} />
      </div>

      <div className="panel">
        <div className="panel-title">{t('模型别名（model_aliases）')}</div>
        <KvTable
          rows={draft.model_aliases}
          onChange={(next) => set('model_aliases', next)}
          keyLabel={t('别名')} valueLabel={t('指向（provider/model）')} keyPlaceholder="fast"
          addLabel={t('添加别名')}
        />
      </div>

      <div className="panel dashed">
        <div className="row wrap">
          <div className="grow">
            <div className="field-label">{t('测试连接')}</div>
            <div className="field-hint">{t('用当前 provider / base_url / key 调一次 /models，只验证鉴权与网络，不消耗 token。')}</div>
          </div>
          <button type="button" className="btn btn-sm" disabled={testing} onClick={() => void runTest()}>
            {testing ? t('测试中…') : t('测试连接')}
          </button>
        </div>
      </div>
    </>
  )
}

// ---------- 角色 ----------

const emptyRoleDraft = (): RoleDraft => ({
  name: '', description: '', model: '', principle: '', skills: [], allow_tools: [], deny_tools: [], prompt: '',
})

const roleToDraft = (r: RoleEntry): RoleDraft => ({
  name: r.name, description: r.description || '', model: r.model || '', principle: r.principle || '',
  skills: r.skills || [], allow_tools: r.allow_tools || [], deny_tools: r.deny_tools || [],
  prompt: r.prompt || '',
})

export function RolesSection({ ctx }: { ctx: SectionCtx }) {
  const { snapshot, onSnapshot, onCommand, toast, reload } = ctx
  const [selected, setSelected] = useState<string | null>(null)
  const [draft, setDraft] = useState<RoleDraft>(emptyRoleDraft())
  const [creating, setCreating] = useState(false)
  const [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false)
  const loaded = useRef(false)

  const editing = selected !== null || creating

  // 首次拿到快照时选中第一个角色；之后只有当前选中项消失（被删）才回落到第一个。
  useEffect(() => {
    if (creating) return
    if (selected && snapshot.roles.some((r) => r.name === selected)) return
    const first = snapshot.roles[0]
    if (!first) return
    if (!loaded.current || selected) {
      loaded.current = true
      setSelected(first.name)
      setDraft(roleToDraft(first))
      setDirty(false)
    }
  }, [snapshot.roles, selected, creating])

  const openEdit = (r: RoleEntry) => {
    setCreating(false)
    setSelected(r.name)
    setDraft(roleToDraft(r))
    setDirty(false)
  }

  const closeEdit = () => {
    setCreating(false)
    setSelected(null)
    setDraft(emptyRoleDraft())
    setDirty(false)
  }

  const startCreate = () => {
    setCreating(true)
    setSelected(null)
    setDraft(emptyRoleDraft())
    setDirty(false)
  }

  const patch = (p: Partial<RoleDraft>) => { setDraft((d) => ({ ...d, ...p })); setDirty(true) }

  const save = async () => {
    if (!draft.name.trim()) { toast(t('请填写角色名'), true); return }
    if (!draft.prompt.trim()) { toast(t('请填写系统提示词'), true); return }
    setBusy(true)
    try {
      const res = await saveRole(draft)
      onSnapshot(res.snapshot)
      toast(t('已保存角色文件 {path}', { path: res.path }))
      setCreating(false)
      setDirty(false)
      const saved = res.snapshot.roles.find((r) => r.name.toLowerCase() === draft.name.trim().toLowerCase())
      if (saved) { setSelected(saved.name); setDraft(roleToDraft(saved)) }
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), true)
    } finally {
      setBusy(false)
    }
  }

  const remove = async () => {
    if (!selected) return
    setBusy(true)
    try {
      const res = await deleteRole(selected)
      onSnapshot(res.snapshot)
      toast(t('已删除角色 @{name}', { name: selected }))
      closeEdit()
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), true)
    } finally {
      setBusy(false)
    }
  }

  // Esc 返回列表，⌘S 保存。
  useEffect(() => {
    if (!editing) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { closeEdit(); return }
      if ((e.metaKey || e.ctrlKey) && e.key === 's') { e.preventDefault(); void save() }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  })

  const current = snapshot.roles.find((r) => r.name === selected)
  const skillNames = snapshot.skills.map((s) => s.name)
  const unknownSkills = draft.skills.filter((s) => !skillNames.includes(s))
  const denyOverlap = draft.allow_tools.filter((a) => draft.deny_tools.includes(a))

  if (editing) {
    return (
      <>
        <div className="role-edit-head">
          <button type="button" className="btn btn-sm btn-ghost" onClick={closeEdit}>{t('← 返回角色列表')}</button>
          <div className="grow">
            <h2>{creating ? t('新建角色') : t('编辑角色 · {name}', { name: draft.name })}</h2>
            <span className="meta">{snapshot.home}/roles/{draft.name.trim().toLowerCase() || '<name>'}.md</span>
          </div>
          <span className={`save-state${dirty ? ' dirty' : ''}`}>{dirty ? t('未保存') : t('已保存')}</span>
          {!creating && current && !current.builtin && (
            <button type="button" className="btn btn-sm btn-ghost" disabled={busy} onClick={() => void remove()}>{t('删除')}</button>
          )}
        </div>

        <div className="editor-layout">
          <div className="editor-card">
            <div className="editor-card-head">
              <div className="editor-card-title grow">{t('基本信息')}</div>
            </div>
            <div className="grid-2">
              <Field label={t('model（可选）')} hint={t('切换该角色时自动切换模型')}>
                <input className="input mono" value={draft.model} placeholder={t('跟随默认')} onChange={(e) => patch({ model: e.target.value })} />
              </Field>
              <Field label="name" hint={t('由文件名决定，改名请重命名文件')}>
                <input className="input mono" value={draft.name} disabled={!creating} onChange={(e) => patch({ name: e.target.value })} />
              </Field>
            </div>
            <Field label="description">
              <input className="input" value={draft.description} onChange={(e) => patch({ description: e.target.value })} />
            </Field>
            <Field label={t('principle（可选 · 核心工作原则）')} hint={t('一句话说明这个角色的取舍标准')}>
              <input className="input" value={draft.principle} onChange={(e) => patch({ principle: e.target.value })} />
            </Field>
          </div>

          <div className="editor-card">
            <div className="editor-card-head">
              <div className="editor-card-title grow">{t('系统提示词')}</div>
              <span className="meta">{draft.prompt.split('\n').length} 行 · {draft.prompt.length} 字</span>
            </div>
            <textarea
              className="textarea prompt-area"
              rows={14}
              value={draft.prompt}
              placeholder={t('描述这个角色的职责、边界与输出格式')}
              onChange={(e) => patch({ prompt: e.target.value })}
            />
            {draft.prompt.trim().length > 0 && draft.prompt.trim().length < 20 && (
              <div className="field-hint">{t('提示词偏短，模型可能抓不住角色边界')}</div>
            )}
          </div>

          <div className="editor-card">
            <div className="editor-card-head">
              <div className="editor-card-title grow">{t('能力与权限')}</div>
            </div>
            <Field label="skills" hint={t('逗号分隔')}>
              <input
                className="input mono"
                value={draft.skills.join(', ')}
                onChange={(e) => patch({ skills: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) })}
              />
            </Field>
            <div className="grid-2">
              <Field label="allow_tools" hint={t('工具白名单，支持 mcp__* 前缀通配')}>
                <input
                  className="input mono"
                  value={draft.allow_tools.join(', ')}
                  onChange={(e) => patch({ allow_tools: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) })}
                />
              </Field>
              <Field label="deny_tools" hint={t('优先于白名单')}>
                <input
                  className="input mono"
                  value={draft.deny_tools.join(', ')}
                  onChange={(e) => patch({ deny_tools: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) })}
                />
              </Field>
            </div>
          </div>

          <div className="editor-card">
            <div className="editor-card-head">
              <div className="editor-card-title grow">{t('保存前校验')}</div>
            </div>
            <div className="checks-row">
              <div className="row2">{t('name 合法')}<span className={`chip ${draft.name.trim() ? 'chip-mint' : 'chip-amber'}`}>{draft.name.trim() ? 'ok' : t('待填')}</span></div>
              <div className="row2">{t('skills 已存在')}<span className={`chip ${unknownSkills.length ? 'chip-amber' : 'chip-mint'}`}>{unknownSkills.length ? unknownSkills.join(', ') : 'ok'}</span></div>
              <div className="row2">{t('deny_tools 覆盖 allow_tools')}<span className={`chip ${denyOverlap.length ? 'chip-amber' : 'chip-mint'}`}>{denyOverlap.length ? denyOverlap.join(', ') : 'ok'}</span></div>
            </div>
          </div>
        </div>

        <div className="sticky-bar">
          <button type="button" className="btn btn-sm btn-solid" disabled={busy} onClick={() => void save()}>
            {busy ? t('保存中…') : creating ? t('创建角色') : t('保存角色')}
          </button>
          <button type="button" className="btn btn-sm btn-ghost" onClick={closeEdit}>{t('取消')}</button>
          <span className="field-hint">{t('⌘S 保存 · Esc 返回列表')}</span>
        </div>
      </>
    )
  }

  return (
    <>
      <div className="set-head">
        <h2>{t('角色')}</h2>
        <p className="set-sub">{t('角色 = 一份 <name>.md（frontmatter + 系统提示词）。切换等价于 /role <name> 或消息前缀 @<name>。')}</p>
      </div>

      <div className="panel-head">
        <div className="panel-title grow">{t('已发现角色 · {n}', { n: snapshot.roles.length })}</div>
        <button type="button" className="btn btn-sm" onClick={() => void reload()}>{t('刷新')}</button>
        <button type="button" className="btn btn-sm btn-solid" onClick={startCreate}><Plus /> {t('新建角色')}</button>
      </div>

      <div className="role-list">
        {snapshot.roles.length === 0 && <div className="field-hint">{t('还没有发现角色。新建一个，或运行时里放 ~/.majortom/roles/<name>.md。')}</div>}
        {snapshot.roles.map((r) => (
          <article key={r.name} className="role-card">
            <div className="role-avatar">{r.name[0]?.toUpperCase() || '?'}</div>
            <div className="role-body">
              <div className="role-name">
                {r.name}
                {r.active && <span className="chip chip-mint">{t('当前')}</span>}
                {r.model && <span className="chip">model: {r.model}</span>}
                {r.builtin && <span className="chip">{t('内置')}</span>}
                {!r.builtin && !r.editable && <span className="chip">{t('只读')}</span>}
              </div>
              {r.description && <p className="role-desc">{r.description}</p>}
              <div className="role-chips">
                {(r.skills || []).map((s) => <span className="chip" key={s}>skill: {s}</span>)}
                {(r.allow_tools || []).length > 0 && <span className="chip">allow: {(r.allow_tools || []).join(', ')}</span>}
                {(r.deny_tools || []).length > 0 && <span className="chip">deny: {(r.deny_tools || []).join(', ')}</span>}
              </div>
              {r.path && <div className="role-path" title={r.path}><FileIcon path={r.path} /><span>{r.path}</span></div>}
            </div>
            <div className="role-actions">
              {r.active
                ? <button type="button" className="btn btn-sm" disabled>{t('当前角色')}</button>
                : <button type="button" className="btn btn-sm" onClick={() => onCommand(`/role ${r.name}`)}>{t('设为当前')}</button>}
              <button type="button" className="btn btn-sm btn-ghost" onClick={() => openEdit(r)}>{t('编辑')}</button>
            </div>
          </article>
        ))}
      </div>
    </>
  )
}


/** roleFilePreview 在浏览器里镜像 Go 端 role.FormatRoleFile 的输出。 */
export function roleFilePreview(d: RoleDraft): string {
  const one = (s: string) => s.replace(/\s+/g, ' ').trim()
  const lines = ['---', `name: ${one(d.name)}`]
  if (one(d.description)) lines.push(`description: ${one(d.description)}`)
  if (one(d.model)) lines.push(`model: ${one(d.model)}`)
  if (one(d.principle)) lines.push(`principle: ${one(d.principle)}`)
  if (d.skills.length) lines.push(`skills: ${d.skills.join(', ')}`)
  if (d.allow_tools.length) lines.push(`allow_tools: ${d.allow_tools.join(', ')}`)
  if (d.deny_tools.length) lines.push(`deny_tools: ${d.deny_tools.join(', ')}`)
  lines.push('---', '', (d.prompt || '').trim())
  return lines.join('\n')
}

// ---------- 技能 ----------

/** skillDir 把 SkillEntry.path（SKILL.md 文件路径，单文件技能则是 xxx.md）还原成可浏览的目录。 */
export function skillDir(path?: string): string {
  const p = (path || '').trim()
  if (!p) return ''
  const cut = Math.max(p.lastIndexOf('/'), p.lastIndexOf('\\'))
  return cut > 0 ? p.slice(0, cut) : ''
}

// ---------- 技能上传 ----------

/** 技能包上传弹窗：拖拽或选择 .zip / .tar.gz，安装到用户级或项目级技能目录。 */
function UploadSkillModal({ ctx, onClose }: { ctx: SectionCtx; onClose: () => void }) {
  const { onSnapshot, toast } = ctx
  const [targets, setTargets] = useState<SkillInstallTarget[]>([])
  const [target, setTarget] = useState('user')
  const [file, setFile] = useState<File | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    let alive = true
    fetchSkillTargets()
      .then((list) => { if (alive && list.length > 0) { setTargets(list); setTarget(list[0].key) } })
      .catch((e: unknown) => { if (alive) setError(e instanceof Error ? e.message : String(e)) })
    return () => { alive = false }
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose() }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const pick = (f: File | null | undefined) => {
    setError('')
    if (!f) return
    if (!/\.(zip|tar\.gz|tgz)$/i.test(f.name)) {
      setError(t('只支持 .zip / .tar.gz 技能包'))
      return
    }
    setFile(f)
  }

  const submit = async () => {
    if (!file || busy) return
    setBusy(true)
    setError('')
    try {
      const res = await uploadSkill(file, target)
      onSnapshot(res.snapshot)
      toast(t('已安装技能到 {path}', { path: res.path }))
      onClose()
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="set-scrim upload-scrim" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <div className="upload-modal" role="dialog" aria-modal="true" aria-label={t('上传技能')}>
        <div className="upload-head">
          <div className="upload-kicker">Upload</div>
          <h3>{t('上传技能')}</h3>
          <p>{t('zip / tar.gz，解压后目录需包含 SKILL.md')}</p>
        </div>

        <div className="upload-body">
          <button
            type="button"
            className="upload-drop"
            onClick={() => inputRef.current?.click()}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => { e.preventDefault(); pick(e.dataTransfer.files?.[0]) }}
          >
            <span className="upload-title">
              {file ? file.name : t('把技能包拖到这里，或点击选择文件')}
            </span>
            <span className="upload-sub">{t('支持 .zip / .tar.gz，单个包不超过 20 MB')}</span>
          </button>
          <input
            ref={inputRef}
            type="file"
            accept=".zip,.tar.gz,.tgz"
            style={{ display: 'none' }}
            onChange={(e) => { pick(e.target.files?.[0]); e.target.value = '' }}
          />

          <div className="field" style={{ marginTop: 12 }}>
            <div className="field-label">{t('安装到')}</div>
            <select className="input" value={target} onChange={(e) => setTarget(e.target.value)}>
              {targets.map((tg) => (
                <option key={tg.key} value={tg.key}>{tg.label}</option>
              ))}
            </select>
          </div>
          <div className="field-hint">{t('同名技能会被覆盖；已勾选到角色的引用保持不变')}</div>
          {error && <div className="field-hint upload-error">{error}</div>}
        </div>

        <div className="upload-foot">
          <button type="button" className="btn btn-sm" onClick={onClose}>{t('取消')}</button>
          <button type="button" className="btn btn-sm btn-solid" disabled={!file || busy} onClick={() => void submit()}>
            {busy ? t('上传中…') : t('上传并安装')}
          </button>
        </div>
      </div>
    </div>
  )
}

export function SkillsSection({ ctx }: { ctx: SectionCtx }) {
  const { snapshot, reload } = ctx
  const [selected, setSelected] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const [uploading, setUploading] = useState(false)

  const skills = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return snapshot.skills
    return snapshot.skills.filter((s) =>
      s.name.toLowerCase().includes(q) || (s.description || '').toLowerCase().includes(q))
  }, [snapshot.skills, query])

  const current = snapshot.skills.find((s) => s.name === selected)

  if (current) {
    // SkillEntry.path 指向 SKILL.md 文件本身；FileBrowser 的 absDir 要的是目录，
    // 传文件路径会让 /api/files/list 报「不是目录」，详情页直接打不开。
    const dir = skillDir(current.path)
    return (
      <>
        <div className="skill-detail-back">
          <button type="button" className="btn btn-sm btn-ghost" onClick={() => setSelected(null)}>{t('← 返回技能列表')}</button>
          <div className="grow">
            <h2>{current.name}</h2>
            <span className="meta">{current.path || ''}</span>
          </div>
        </div>
        {dir && <FileBrowser absDir={dir} height={520} />}
      </>
    )
  }

  return (
    <>
      <div className="set-head">
        <h2>{t('技能')}</h2>
        <p className="set-sub">{t('只读展示已发现技能（等价 /skills）。目录：$MAJORTOM_SKILLS → ./.majortom/skills → ~/.majortom/skills → ~/.claude/skills…')}</p>
      </div>

      <div className="panel-head">
        <div className="panel-title grow">{t('已发现技能 · {n}', { n: snapshot.skills.length })}</div>
        <div className="search-box" style={{ maxWidth: 200 }}>
          <Search size={13} aria-hidden="true" />
          <input
            className="input"
            placeholder={t('搜索技能')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
        <button type="button" className="btn btn-sm" onClick={() => void reload()}>{t('刷新')}</button>
        <button type="button" className="btn btn-sm" onClick={() => setUploading(true)}>{t('上传')}</button>
      </div>

      <div className="skill-list">
        {skills.length === 0 && <div className="field-hint">{t('（还没有发现技能）')}</div>}
        {skills.map((s) => (
          <button key={s.name} type="button" className="skill-item" onClick={() => setSelected(s.name)}>
            <span className="skill-item-icon"><FolderIcon /></span>
            <span className="skill-item-body">
              <span className="skill-item-name">{s.name}</span>
              {s.description && <p className="skill-item-desc">{s.description}</p>}
              {s.path && <span className="skill-item-path">{s.path}</span>}
            </span>
            <span className="skill-item-actions"><span className="btn btn-sm">{t('查看')}</span></span>
          </button>
        ))}
      </div>

      {uploading && <UploadSkillModal ctx={ctx} onClose={() => setUploading(false)} />}
    </>
  )
}

// ---------- 权限与审批 ----------

export function PermSection({ ctx }: { ctx: SectionCtx }) {
  const { draft, set, snapshot } = ctx
  return (
    <>
      <div className="set-head">
        <h2>{t('权限与审批')}</h2>
        <p className="set-sub">approval_mode · permission_profile · role_permissions · workspace_permissions</p>
      </div>

      <div className="panel">
        <div className="panel-title">{t('审批模式')}</div>
        <Field label="approval_mode" hint={t('manual 会弹审批卡片；auto 下需要审批的调用一律放行（forbidden 拒绝）。')}>
          <Seg
            value={draft.approval_mode}
            options={[{ value: 'manual', label: t('manual（询问用户）') }, { value: 'auto', label: t('auto（无人值守）') }]}
            onChange={(v) => set('approval_mode', v)}
          />
        </Field>
        <Field label={t('权限画像 permission_profile')} hint={t('留空则跟随 approval_mode。full 等于放行所有工具，谨慎使用。')}>
          <Seg
            value={draft.permission_profile}
            options={[{ value: '', label: t('跟随') }, ...PERMISSION_OPTIONS]}
            onChange={(v) => set('permission_profile', v)}
          />
        </Field>
      </div>

      <div className="panel">
        <div className="panel-title">{t('具名权限预设（permission_presets）')}</div>
        <p className="set-sub">{t('预设把权限画像与审批模式捆绑成一个可切换的名字；内置 readonly / ask / auto / full，同名行覆盖内置预设，新行追加。')}</p>
        <PermissionPresetsTable
          presets={draft.permission_presets || []}
          onChange={(next) => set('permission_presets', next)}
        />
        <div className="row wrap" style={{ marginTop: 12 }}>
          <Field label={t('默认预设 default_permission_preset')} hint={t('新会话未指定预设时使用它；留空则跟随上面的权限画像 + 审批模式。')}>
            <select
              className="input"
              value={draft.default_permission_preset || ''}
              onChange={(e) => set('default_permission_preset', e.target.value)}
            >
              <option value="">{t('跟随权限画像')}</option>
              {(draft.permission_presets || []).map((p) => (
                <option key={p.name} value={p.name}>{p.label || p.name}</option>
              ))}
            </select>
          </Field>
        </div>
        <div className="switch-row">
          <div className="txt"><b>{t('跳过预设确认 permission_skip_confirmations')}</b><span>{t('开启后切到需确认的预设（如 full）不再弹确认。')}</span></div>
          <Switch
            on={Boolean(draft.permission_skip_confirmations)}
            onChange={(v) => set('permission_skip_confirmations', v)}
            label={t('跳过预设确认')}
          />
        </div>
      </div>

      <div className="panel">
        <div className="panel-title">{t('按角色覆盖（role_permissions）')}</div>
        <KvTable
          rows={draft.role_permissions} onChange={(next) => set('role_permissions', next)}
          keyLabel={t('角色')} valueLabel={t('权限画像')} keyPlaceholder="ops"
          valueOptions={PERMISSION_OPTIONS} addLabel={t('添加')}
        />
      </div>

      <div className="panel">
        <div className="panel-title">{t('按工作区覆盖（workspace_permissions）')}</div>
        <KvTable
          rows={draft.workspace_permissions} onChange={(next) => set('workspace_permissions', next)}
          keyLabel={t('工作区路径')} valueLabel={t('权限画像')} keyPlaceholder="/srv/prod"
          valueOptions={PERMISSION_OPTIONS} addLabel={t('添加')}
        />
      </div>

      <div className="panel">
        <div className="switch-row">
          <div className="txt"><b>{t('审计日志 audit_log')}</b><span>{t('写入 <data_dir>/audit.jsonl，设为 off 关闭（改动需重启）。当前 data_dir：{dir}', { dir: snapshot.data_dir })}</span></div>
          <Switch on={draft.audit_enabled} onChange={(v) => set('audit_enabled', v)} label={t('审计日志')} />
        </div>
        <div className="switch-row">
          <div className="txt"><b>{t('工具链埋点 telemetry')}</b><span>{t('写入 <data_dir>/traces/toolchain.jsonl（改动需重启）。')}</span></div>
          <Switch on={draft.telemetry_enabled} onChange={(v) => set('telemetry_enabled', v)} label={t('工具链埋点')} />
        </div>
      </div>
    </>
  )
}

// ---------- 上下文与记忆 ----------

export function CtxSection({ ctx }: { ctx: SectionCtx }) {
  const { draft, set, snapshot } = ctx
  const ratio = draft.compact_ratio || 0.75
  const ctxWindow = draft.context_window > 0 ? draft.context_window : 128000
  return (
    <>
      <div className="set-head">
        <h2>{t('上下文与记忆')}</h2>
        <p className="set-sub">{t('对应 max_steps、memory_window、auto_compact、compact_ratio、compress_threshold。其中 max_steps / memory_window / compress_threshold 改动需重启。')}</p>
      </div>
      <div className="panel">
        <div className="panel-title">{t('自动压缩')}</div>
        <div className="switch-row">
          <div className="txt"><b>auto_compact</b><span>{t('上下文占用达到 compact_ratio × context_window 时，把历史中段压成摘要，保留头部锚点与最近对话。')}</span></div>
          <Switch on={draft.auto_compact} onChange={(v) => set('auto_compact', v)} label="auto_compact" />
        </div>
        <div className="field" style={{ marginTop: 12 }}>
          <div className="field-head">
            <span className="field-label">compact_ratio</span>
            <span className="chip chip-usage">{Number(ratio).toFixed(2)}</span>
          </div>
          <input
            type="range" min="0.4" max="0.95" step="0.05" value={ratio}
            style={{ width: '100%' }}
            onChange={(e) => set('compact_ratio', Number(e.target.value))}
          />
          <div className="field-hint">{t('{ratio} ≈ {ctx}k 上下文在 ~{at}k 时触发压缩。', { ratio: Number(ratio).toFixed(2), ctx: Math.round(ctxWindow / 1000), at: Math.round((ctxWindow * ratio) / 1000) })}</div>
        </div>
        <div className="grid-2">
          <Field label="memory_window" hint={t('历史消息条数窗口。')}>
            <input className="input mono" type="number" value={draft.memory_window} onChange={(e) => set('memory_window', Number(e.target.value) || 0)} />
          </Field>
          <Field label="compress_threshold" hint={t('0 = 按真实 context_window − reserve_tokens 自动计算。')}>
            <input className="input mono" type="number" value={draft.compress_threshold} onChange={(e) => set('compress_threshold', Number(e.target.value) || 0)} />
          </Field>
        </div>
      </div>
      <div className="panel">
        <div className="panel-title">{t('单轮步数上限')}</div>
        <Field label="max_steps" hint={t('0 = 不限制（默认）。')}>
          <input className="input mono" type="number" style={{ maxWidth: 180 }} value={draft.max_steps} onChange={(e) => set('max_steps', Number(e.target.value) || 0)} />
        </Field>
        <div className="field-hint">{t('当前运行时：data_dir {dir}', { dir: snapshot.data_dir })}</div>
      </div>
    </>
  )
}

// ---------- MCP 与 Hooks ----------

const HOOK_EVENTS = [
  'before_tool', 'after_tool', 'before_approval', 'session_start', 'session_end',
  'turn_start', 'turn_end', 'turn_error', 'approval_waiting',
  'plan_awaiting_approval', 'goal_completed', 'question_waiting',
]

export function ExtSection({ ctx }: { ctx: SectionCtx }) {
  const { draft, set } = ctx
  const servers = draft.mcp_servers
  const hooks = draft.hooks
  const patchServer = (i: number, patch: Partial<MCPServerConfig>) =>
    set('mcp_servers', servers.map((s, idx) => (idx === i ? { ...s, ...patch } : s)))
  const patchHook = (i: number, patch: Partial<HookConfig>) =>
    set('hooks', hooks.map((h, idx) => (idx === i ? { ...h, ...patch } : h)))

  return (
    <>
      <div className="set-head">
        <h2>{t('MCP 与 Hooks')}</h2>
        <p className="set-sub">{t('对应 [[mcp_servers]] 与 [[hooks]]；项目级 MCP 放在 .mjt/.mcp.json（需先 trust）。改动保存后需重启服务生效。')}</p>
      </div>
      <div className="panel">
        <div className="panel-head">
          <div className="panel-title grow">{t('MCP 服务器')}</div>
          <button type="button" className="btn btn-sm" onClick={() => set('mcp_servers', [...servers, { name: '', command: '', args: [] }])}><Plus /> {t('添加 server')}</button>
        </div>
        <div className="tbl-wrap">
          <table className="tbl">
            <thead><tr><th>name</th><th>command</th><th>{t('args（空格分隔）')}</th><th className="ta-r" /></tr></thead>
            <tbody>
              {servers.length === 0 && <tr><td colSpan={4} className="tbl-empty">{t('（未配置 MCP 服务器）')}</td></tr>}
              {servers.map((s, i) => (
                <tr key={i}>
                  <td><input className="input mono" value={s.name} onChange={(e) => patchServer(i, { name: e.target.value })} /></td>
                  <td><input className="input mono" value={s.command} onChange={(e) => patchServer(i, { command: e.target.value })} /></td>
                  <td><input className="input mono" value={(s.args || []).join(' ')} onChange={(e) => patchServer(i, { args: e.target.value.split(/\s+/).filter(Boolean) })} /></td>
                  <td className="ta-r"><button type="button" className="btn btn-xs" onClick={() => set('mcp_servers', servers.filter((_, idx) => idx !== i))}>{t('删除')}</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      <div className="panel">
        <div className="panel-head">
          <div className="panel-title grow">{t('生命周期 Hooks')}</div>
          <button type="button" className="btn btn-sm" onClick={() => set('hooks', [...hooks, { name: '', event: 'before_tool', command: '', timeout_seconds: 10, fail_closed: false }])}><Plus /> {t('添加 hook')}</button>
        </div>
        <div className="tbl-wrap">
          <table className="tbl">
            <thead><tr><th>name</th><th>event</th><th>command</th><th>timeout</th><th>fail_closed</th><th className="ta-r" /></tr></thead>
            <tbody>
              {hooks.length === 0 && <tr><td colSpan={6} className="tbl-empty">{t('（未配置 hook）')}</td></tr>}
              {hooks.map((h, i) => (
                <tr key={i}>
                  <td><input className="input mono" value={h.name} onChange={(e) => patchHook(i, { name: e.target.value })} /></td>
                  <td>
                    <select className="input" value={h.event} onChange={(e) => patchHook(i, { event: e.target.value })}>
                      {HOOK_EVENTS.map((ev) => <option key={ev} value={ev}>{ev}</option>)}
                    </select>
                  </td>
                  <td><input className="input mono" value={h.command} onChange={(e) => patchHook(i, { command: e.target.value })} /></td>
                  <td><input className="input mono" type="number" style={{ maxWidth: 80 }} value={h.timeout_seconds ?? 10} onChange={(e) => patchHook(i, { timeout_seconds: Number(e.target.value) || 0 })} /></td>
                  <td><input type="checkbox" checked={Boolean(h.fail_closed)} onChange={(e) => patchHook(i, { fail_closed: e.target.checked })} /></td>
                  <td className="ta-r"><button type="button" className="btn btn-xs" onClick={() => set('hooks', hooks.filter((_, idx) => idx !== i))}>{t('删除')}</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </>
  )
}

// ---------- 规则 ----------

export function RulesSection({ ctx, rulesText, setRulesText, trusted, setTrusted }: {
  ctx: SectionCtx
  rulesText: string
  setRulesText: (v: string) => void
  trusted: boolean
  setTrusted: (v: boolean) => void
}) {
  const { snapshot, onCommand } = ctx
  const rules = snapshot.rules
  return (
    <>
      <div className="set-head">
        <h2>{t('规则')}</h2>
        <p className="set-sub">{t('对应 .mjt/AGENTS.md 与 .majortom/rules/*.md；只有信任项目后才生效。')} <code>{rules.global_path}</code></p>
      </div>
      <div className="panel">
        <div className="panel-title">{t('全局规则（AGENTS.md）')}</div>
        <textarea
          className="textarea rules-text" rows={10} value={rulesText}
          onChange={(e) => setRulesText(e.target.value)}
          placeholder="# 全局规则…"
        />
        <div className="field-hint" style={{ marginTop: 6 }}>{t('保存在 {path}；随「保存并应用」一起写入。', { path: rules.global_path })}</div>
      </div>
      <div className="panel">
        <div className="switch-row">
          <div className="txt">
            <b>trust_project</b>
            <span>{t('信任当前项目，加载 .mjt/AGENTS.md 与 .majortom/rules/*.md（等价 /trust on）。当前工作区 {root}。', { root: rules.project_root })}</span>
          </div>
          <Switch on={trusted} onChange={setTrusted} label="trust_project" />
        </div>
        <div className="switch-row">
          <div className="txt">
            <b>{t('项目规则 · {path}', { path: rules.project_path })}</b>
            <span>{trusted ? (rules.project_content ? t('已信任并加载') : t('已信任，但文件尚不存在')) : `${t('未信任，暂不生效')}${(rules.untrusted || []).length ? `: ${(rules.untrusted || []).join(', ')}` : ''}`}</span>
          </div>
          <button type="button" className="btn btn-sm" onClick={() => onCommand('/init')}>{t('运行 /init 生成')}</button>
        </div>
        {trusted && rules.project_content && (
          <pre className="src-preview" style={{ marginTop: 10 }}>{rules.project_content}</pre>
        )}
      </div>
    </>
  )
}

// ---------- 通用（界面语言） ----------

/** LANG_OPTIONS 是设置界面可选的语言：默认中文与英文。 */
export const LANG_OPTIONS = I18N_LANGS

export function GeneralSection({ ctx }: { ctx: SectionCtx }) {
  const { draft, set } = ctx
  const lang = draft.language || 'zh'
  return (
    <>
      <div className="set-head">
        <h2>{t('通用')}</h2>
        <p className="set-sub">{t('对应 {key}。默认中文，可选英文。', { key: 'language' })}</p>
      </div>
      <div className="panel">
        <div className="panel-title">{t('界面语言')}</div>
        <Field label="language" hint={t('控制界面与回复使用的语言；保存后立即生效。')}>
          <Seg value={lang} options={LANG_OPTIONS} onChange={(v) => set('language', v)} />
        </Field>
      </div>
    </>
  )
}

// ---------- 关于 ----------

export function AboutSection({ ctx }: { ctx: SectionCtx }) {
  const { snapshot, draft } = ctx
  return (
    <>
      <div className="set-head">
        <h2>{t('关于')}</h2>
        <p className="set-sub">{t('路径与版本信息；配置以文件为准，界面只是它的一个编辑器。')}</p>
      </div>
      <div className="panel">
        <div className="tbl-wrap">
          <table className="tbl">
            <tbody>
              <tr><th>{t('配置文件')}</th><td className="mono"><span className="path-cell"><FileIcon path={snapshot.config_path} /><span>{snapshot.config_path}</span></span></td></tr>
              <tr><th>{t('主目录')}</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.home}</span></span></td></tr>
              <tr><th>{t('数据目录')}</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.data_dir}</span></span></td></tr>
              <tr><th>{t('工作区')}</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.workspace}</span></span></td></tr>
              <tr><th>{t('角色目录')}</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.home}/roles/</span></span></td></tr>
              <tr><th>{t('技能目录')}</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.home}/skills/</span></span></td></tr>
              <tr><th>{t('版本')}</th><td className="mono">majortom {snapshot.version}</td></tr>
            </tbody>
          </table>
        </div>
      </div>
      <div className="panel">
        <details className="adv" open>
          <summary>{t('config.toml 预览（当前草稿；保存后才写入）')}</summary>
          <pre className="src-preview" style={{ marginTop: 10 }}>{tomlPreview(draft)}</pre>
        </details>
      </div>
    </>
  )
}

/** tomlPreview 只是给人看的草稿概览，不保证与 Go 端编码逐字节一致。 */
export function tomlPreview(s: SettingsPayload): string {
  const q = (v: string) => JSON.stringify(v)
  const lines: string[] = []
  lines.push(`provider = ${q(s.provider)}`)
  if (s.base_url) lines.push(`base_url = ${q(s.base_url)}`)
  lines.push(`api_key = ${q(s.api_key_set ? t('…（已配置，不回显）') : '')}`)
  lines.push(`model = ${q(s.model)}`)
  if (s.reasoning_effort) lines.push(`reasoning_effort = ${q(s.reasoning_effort)}`)
  lines.push(`show_thinking = ${s.show_thinking !== false}`)
  lines.push(`max_steps = ${s.max_steps}`)
  lines.push(`approval_mode = ${q(s.approval_mode)}`)
  if (s.permission_profile) lines.push(`permission_profile = ${q(s.permission_profile)}`)
  if (s.default_permission_preset) lines.push(`default_permission_preset = ${q(s.default_permission_preset)}`)
  if (s.permission_skip_confirmations) lines.push('permission_skip_confirmations = true')
  lines.push(`auto_compact = ${s.auto_compact}`)
  lines.push(`compact_ratio = ${s.compact_ratio}`)
  lines.push(`memory_window = ${s.memory_window}`)
  lines.push(`compress_threshold = ${s.compress_threshold}`)
  lines.push(`context_window = ${s.context_window}`)
  lines.push(`max_tokens = ${s.max_tokens}`)
  lines.push(`reserve_tokens = ${s.reserve_tokens}`)
  lines.push(`audit_log = ${q(s.audit_enabled ? '' : 'off')}`)
  lines.push(`telemetry = ${q(s.telemetry_enabled ? 'on' : 'off')}`)
  lines.push(`language = ${q(s.language || 'zh')}`)
  const aliases = Object.entries(s.model_aliases)
  if (aliases.length) {
    lines.push('', '[model_aliases]')
    for (const [k, v] of aliases) lines.push(`${k} = ${q(v)}`)
  }
  const rolePerms = Object.entries(s.role_permissions)
  if (rolePerms.length) {
    lines.push('', '[role_permissions]')
    for (const [k, v] of rolePerms) lines.push(`${k} = ${q(v)}`)
  }
  const wsPerms = Object.entries(s.workspace_permissions)
  if (wsPerms.length) {
    lines.push('', '[workspace_permissions]')
    for (const [k, v] of wsPerms) lines.push(`${q(k)} = ${q(v)}`)
  }
  for (const p of s.permission_presets || []) {
    if (!p.name) continue
    lines.push('', '[[permission_presets]]', `name = ${q(p.name)}`, `profile = ${q(p.profile)}`)
    if (p.approval_mode) lines.push(`approval_mode = ${q(p.approval_mode)}`)
    if (p.label) lines.push(`label = ${q(p.label)}`)
    if (p.description) lines.push(`description = ${q(p.description)}`)
    if (p.requires_confirmation) lines.push('requires_confirmation = true')
  }
  if (s.models.length) {
    for (const m of s.models) {
      lines.push('', '[[models]]', `provider = ${q(m.provider)}`, `model = ${q(m.model)}`)
      if (m.context_window) lines.push(`context_window = ${m.context_window}`)
      if (m.max_output) lines.push(`max_output = ${m.max_output}`)
      if (m.reasoning) lines.push('reasoning = true')
      if (m.input_price) lines.push(`input_price = ${m.input_price}`)
      if (m.output_price) lines.push(`output_price = ${m.output_price}`)
    }
  }
  for (const srv of s.mcp_servers) {
    if (!srv.name && !srv.command) continue
    lines.push('', '[[mcp_servers]]', `name = ${q(srv.name)}`, `command = ${q(srv.command)}`)
    if (srv.args && srv.args.length) lines.push(`args = [${srv.args.map(q).join(', ')}]`)
  }
  for (const h of s.hooks) {
    if (!h.command) continue
    lines.push('', '[[hooks]]', `name = ${q(h.name)}`, `event = ${q(h.event)}`, `command = ${q(h.command)}`)
    if (h.timeout_seconds) lines.push(`timeout_seconds = ${h.timeout_seconds}`)
    if (h.fail_closed) lines.push('fail_closed = true')
  }
  return lines.join('\n')
}
