import { useEffect, useMemo, useRef, useState } from 'react'
import { Plus } from 'lucide-react'
import { deleteRole, saveRole, testConnection } from '../../api'
import { FileIcon, FolderIcon } from '../FileIcon'
import type {
  HookConfig, MCPServerConfig, ModelConfig, RoleDraft, RoleEntry, SettingsPayload, SettingsSnapshot,
} from '../../types'
import { Field, KvTable, ModelsTable, Seg, Switch } from './controls'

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
    if (draft.model) add(draft.provider, draft.model, '当前')
    for (const m of draft.models) add(m.provider || draft.provider, m.model, '自定义')
    for (const [alias, target] of Object.entries(draft.model_aliases)) {
      const [p, id] = target.includes('/') ? target.split('/', 2) : [draft.provider, target]
      if (id) add(p, id, `别名 ${alias}`)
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
        <h2>模型与 LLM</h2>
        <p className="set-sub">对应 <code>config.toml</code> 顶层键。保存后写入 <code>{snapshot.config_path}</code>（0600），当前会话立即切换模型。</p>
      </div>

      <div className="status-strip">
        <span className="dot-on" />
        <strong>{draft.provider} / {draft.model || '（未设置）'}</strong>
        <span className="sep">·</span><span>ctx {draft.context_window > 0 ? draft.context_window : '跟随模型'}</span>
        <span className="sep">·</span><span>max out {draft.max_tokens > 0 ? draft.max_tokens : '跟随模型'}</span>
        <span className="sep">·</span><span>{thinkingOn ? `思考 ${draft.reasoning_effort || '默认'}` : '思考 关闭'}</span>
        <span className="sep">·</span><span>{draft.api_key_set ? `key ${draft.api_key_mask}` : 'key 未配置'}</span>
      </div>

      <div className="panel">
        <div className="panel-title">连接</div>
        <div className="grid-2">
          <Field label="Provider" hint="决定协议与 base_url 默认值（chat/completions 或 messages）。">
            <Seg
              value={draft.provider}
              options={[{ value: 'openai', label: 'OpenAI 兼容' }, { value: 'anthropic', label: 'Anthropic' }]}
              onChange={(v) => set('provider', v)}
            />
          </Field>
          <Field label="Base URL" hint="Ollama：http://127.0.0.1:11434/v1">
            <input className="input mono" value={draft.base_url} onChange={(e) => set('base_url', e.target.value)} />
          </Field>
        </div>
        <Field
          label="API Key"
          badge={draft.api_key_set ? '已配置' : '未配置'}
          hint={`留空回退环境变量 MAJORTOM_API_KEY / OPENAI_API_KEY${draft.api_key_env_fallback ? '（当前已由环境变量提供）' : ''}。界面不回传明文，只回显掩码；填写后保存才会替换。`}
        >
          <div className="row wrap">
            {draft.api_key_set && !apiKeyInput && (
              <input className="input mono grow" type={showKey ? 'text' : 'password'} value={draft.api_key_mask} readOnly />
            )}
            <input
              className="input mono grow"
              type={showKey ? 'text' : 'password'}
              placeholder={draft.api_key_set ? '输入新 key 以替换（留空保持不变）' : 'sk-…'}
              value={apiKeyInput}
              onChange={(e) => {
                setApiKeyInput(e.target.value)
                if (e.target.value.trim()) set('api_key', e.target.value)
                else set('api_key', '')
              }}
            />
            <button type="button" className="btn btn-sm" onClick={() => setShowKey((v) => !v)}>{showKey ? '隐藏' : '显示'}</button>
          </div>
        </Field>
      </div>

      <div className="panel">
        <div className="panel-title">默认模型</div>
        <div className="row wrap">
          <select className="input grow" value={draft.model} onChange={(e) => set('model', e.target.value)}>
            {!modelOptions.some((o) => o.value === draft.model) && <option value={draft.model}>{draft.model || '（未设置）'}</option>}
            {modelOptions.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
          </select>
          <input
            className="input mono" style={{ maxWidth: 220 }} placeholder="或直接输入 model id"
            value={draft.model} onChange={(e) => set('model', e.target.value)}
          />
        </div>
        <div className="field-hint" style={{ marginTop: 6 }}>
          列表来源：<code>[[models]]</code> 自定义 → <code>model_aliases</code> → 当前模型；provier 的 <code>/models</code> 动态发现缓存在后端。
        </div>

        <div className="switch-row" style={{ marginTop: 12 }}>
          <div className="txt">
            <b>思考模式 reasoning_effort</b>
            <span>
              {thinkingOn
                ? '开启：按下方档位发送思考参数；「默认」留空交给服务端（部分网关默认开启隐藏思考）。'
                : '关闭：保存后请求发送 thinking disabled，不产生隐藏思考，响应更快、更省 token。'}
            </span>
          </div>
          <Switch on={thinkingOn} onChange={toggleThinking} label="思考模式" />
        </div>
        {thinkingOn && (
          <div className="field" style={{ marginTop: 10 }}>
            <div className="field-head">
              <span className="field-label">推理强度档位</span>
            </div>
            <Seg
              value={draft.reasoning_effort}
              options={[
                { value: '', label: '默认' }, { value: 'low', label: 'low' },
                { value: 'medium', label: 'medium' }, { value: 'high', label: 'high' }, { value: 'xhigh', label: 'xhigh' },
              ]}
              onChange={(v) => { setLastEffort(v); set('reasoning_effort', v) }}
            />
            <div className="field-hint">
              low/medium/high/xhigh 会发送 <code>thinking enabled + budget_tokens</code>；部分网关忽略 budget_tokens，此时效果与「默认」接近。
            </div>
          </div>
        )}

        <details className="adv">
          <summary>高级：上下文窗口与输出预算</summary>
          <div className="grid-2" style={{ marginTop: 10 }}>
            <Field label="context_window" badge="0 = 跟随模型">
              <input className="input mono" type="number" value={draft.context_window} onChange={(e) => set('context_window', Number(e.target.value) || 0)} />
            </Field>
            <Field label="max_tokens" hint="0 = 使用模型元数据默认值。推理模型可调大到 32768。">
              <input className="input mono" type="number" value={draft.max_tokens} onChange={(e) => set('max_tokens', Number(e.target.value) || 0)} />
            </Field>
            <Field label="reserve_tokens" hint="压缩阈值 = ctx − reserve_tokens。">
              <input className="input mono" type="number" value={draft.reserve_tokens} onChange={(e) => set('reserve_tokens', Number(e.target.value) || 0)} />
            </Field>
            <Field label="max_steps" hint="0 = 单轮不限步数（改动需重启）。">
              <input className="input mono" type="number" value={draft.max_steps} onChange={(e) => set('max_steps', Number(e.target.value) || 0)} />
            </Field>
          </div>
        </details>
      </div>

      <div className="panel">
        <div className="panel-head">
          <div className="panel-title grow">自定义模型（[[models]]）</div>
        </div>
        <ModelsTable models={draft.models} onChange={(next: ModelConfig[]) => set('models', next)} />
      </div>

      <div className="panel">
        <div className="panel-title">模型别名（model_aliases）</div>
        <KvTable
          rows={draft.model_aliases}
          onChange={(next) => set('model_aliases', next)}
          keyLabel="别名" valueLabel="指向（provider/model）" keyPlaceholder="fast"
          addLabel="添加别名"
        />
      </div>

      <div className="panel dashed">
        <div className="row wrap">
          <div className="grow">
            <div className="field-label">测试连接</div>
            <div className="field-hint">用当前 provider / base_url / key 调一次 <code>/models</code>，只验证鉴权与网络，不消耗 token。</div>
          </div>
          <button type="button" className="btn btn-sm" disabled={testing} onClick={() => void runTest()}>
            {testing ? '测试中…' : '测试连接'}
          </button>
        </div>
      </div>
    </>
  )
}

// ---------- 角色 ----------

const emptyRoleDraft = (): RoleDraft => ({
  name: '', description: '', model: '', skills: [], allow_tools: [], deny_tools: [], prompt: '',
})

const roleToDraft = (r: RoleEntry): RoleDraft => ({
  name: r.name, description: r.description || '', model: r.model || '',
  skills: r.skills || [], allow_tools: r.allow_tools || [], deny_tools: r.deny_tools || [],
  prompt: r.prompt || '',
})

export function RolesSection({ ctx }: { ctx: SectionCtx }) {
  const { snapshot, onSnapshot, onCommand, toast, reload } = ctx
  const [selected, setSelected] = useState<string | null>(null)
  const [draft, setDraft] = useState<RoleDraft>(emptyRoleDraft())
  const [creating, setCreating] = useState(false)
  const [busy, setBusy] = useState(false)
  const loaded = useRef(false)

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
    }
  }, [snapshot.roles, selected, creating])

  const pick = (r: RoleEntry) => {
    setCreating(false)
    setSelected(r.name)
    setDraft(roleToDraft(r))
  }

  const startCreate = () => {
    setCreating(true)
    setSelected(null)
    setDraft(emptyRoleDraft())
  }

  const save = async () => {
    if (!draft.name.trim()) { toast('请填写角色名', true); return }
    if (!draft.prompt.trim()) { toast('请填写系统提示词', true); return }
    setBusy(true)
    try {
      const res = await saveRole(draft)
      onSnapshot(res.snapshot)
      toast(`已保存角色文件 ${res.path}`)
      setCreating(false)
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
      toast(`已删除角色 @${selected}`)
      setSelected(null)
      setDraft(emptyRoleDraft())
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), true)
    } finally {
      setBusy(false)
    }
  }

  const current = snapshot.roles.find((r) => r.name === selected)

  return (
    <>
      <div className="set-head">
        <h2>角色</h2>
        <p className="set-sub">角色 = 一份 <code>&lt;name&gt;.md</code>（frontmatter + 系统提示词）。切换等价于 <code>/role &lt;name&gt;</code> 或消息前缀 <code>@&lt;name&gt;</code>。</p>
      </div>

      <div className="panel-head">
        <div className="panel-title grow">已发现角色 · {snapshot.roles.length}</div>
        <button type="button" className="btn btn-sm" onClick={() => void reload()}>刷新</button>
        <button type="button" className="btn btn-sm btn-solid" onClick={startCreate}><Plus /> 新建角色</button>
      </div>

      <div className="role-list">
        {snapshot.roles.length === 0 && <div className="field-hint">还没有发现角色。新建一个，或运行时里放 <code>~/.majortom/roles/&lt;name&gt;.md</code>。</div>}
        {snapshot.roles.map((r) => (
          <article key={r.name} className={`role-card${r.name === selected && !creating ? ' on' : ''}`}>
            <div className="role-avatar">{r.name[0]?.toUpperCase() || '?'}</div>
            <div className="role-body">
              <div className="role-name">
                {r.name}
                {r.active && <span className="chip chip-mint">当前</span>}
                {r.model && <span className="chip">model: {r.model}</span>}
                {r.builtin && <span className="chip">内置</span>}
                {!r.builtin && !r.editable && <span className="chip">只读</span>}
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
                ? <button type="button" className="btn btn-sm" disabled>当前角色</button>
                : <button type="button" className="btn btn-sm" onClick={() => onCommand(`/role ${r.name}`)}>设为当前</button>}
              <button type="button" className="btn btn-sm btn-ghost" onClick={() => pick(r)}>编辑</button>
            </div>
          </article>
        ))}
      </div>

      {(selected || creating) && (
        <div className="panel" style={{ marginTop: 14 }}>
          <div className="panel-head">
            <div className="panel-title grow">{creating ? '新建角色' : `编辑角色 · ${draft.name}`}</div>
            {!creating && current && !current.builtin && (
              <button type="button" className="btn btn-sm btn-ghost role-delete" disabled={busy} onClick={() => void remove()}>删除</button>
            )}
          </div>
          <div className="split">
            <div>
              <div className="grid-2">
                <Field label="name" hint="字母数字、连字符、下划线；决定文件名">
                  <input className="input mono" value={draft.name} disabled={!creating} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
                </Field>
                <Field label="model（可选）" hint="切换该角色时自动切换模型">
                  <input className="input mono" value={draft.model} placeholder="跟随默认" onChange={(e) => setDraft({ ...draft, model: e.target.value })} />
                </Field>
              </div>
              <Field label="description">
                <input className="input" value={draft.description} onChange={(e) => setDraft({ ...draft, description: e.target.value })} />
              </Field>
              <Field label="skills" hint="逗号分隔">
                <input className="input mono" value={draft.skills.join(', ')} onChange={(e) => setDraft({ ...draft, skills: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) })} />
              </Field>
              <div className="grid-2">
                <Field label="allow_tools" hint="工具白名单，支持 mcp__* 前缀通配">
                  <input className="input mono" value={draft.allow_tools.join(', ')} onChange={(e) => setDraft({ ...draft, allow_tools: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) })} />
                </Field>
                <Field label="deny_tools" hint="优先于白名单">
                  <input className="input mono" value={draft.deny_tools.join(', ')} onChange={(e) => setDraft({ ...draft, deny_tools: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) })} />
                </Field>
              </div>
              <Field label="系统提示词（正文）">
                <textarea className="textarea" rows={5} value={draft.prompt} onChange={(e) => setDraft({ ...draft, prompt: e.target.value })} />
              </Field>
              <div className="row">
                <button type="button" className="btn btn-sm btn-solid" disabled={busy} onClick={() => void save()}>
                  {busy ? '保存中…' : creating ? '创建角色' : '保存角色'}
                </button>
                <button type="button" className="btn btn-sm btn-ghost" onClick={() => { setCreating(false); const r = snapshot.roles.find((x) => x.name === selected); if (r) setDraft(roleToDraft(r)); else { setSelected(null); setDraft(emptyRoleDraft()) } }}>
                  取消
                </button>
                <span className="field-hint">保存即写入 <code>{snapshot.home}/roles/{draft.name.trim().toLowerCase() || '<name>'}.md</code></span>
              </div>
            </div>
            <div>
              <div className="field-label" style={{ marginBottom: 6 }}>源文件预览</div>
              <pre className="src-preview">{roleFilePreview(draft)}</pre>
            </div>
          </div>
        </div>
      )}
    </>
  )
}

/** roleFilePreview 在浏览器里镜像 Go 端 role.FormatRoleFile 的输出。 */
export function roleFilePreview(d: RoleDraft): string {
  const one = (s: string) => s.replace(/\s+/g, ' ').trim()
  const lines = ['---', `name: ${one(d.name)}`]
  if (one(d.description)) lines.push(`description: ${one(d.description)}`)
  if (one(d.model)) lines.push(`model: ${one(d.model)}`)
  if (d.skills.length) lines.push(`skills: ${d.skills.join(', ')}`)
  if (d.allow_tools.length) lines.push(`allow_tools: ${d.allow_tools.join(', ')}`)
  if (d.deny_tools.length) lines.push(`deny_tools: ${d.deny_tools.join(', ')}`)
  lines.push('---', '', (d.prompt || '').trim())
  return lines.join('\n')
}

// ---------- 技能 ----------

export function SkillsSection({ ctx }: { ctx: SectionCtx }) {
  const { snapshot, reload } = ctx
  return (
    <>
      <div className="set-head">
        <h2>技能</h2>
        <p className="set-sub">只读展示已发现技能（等价 <code>/skills</code>）。目录：<code>$MAJORTOM_SKILLS</code> → <code>./.majortom/skills</code> → <code>~/.majortom/skills</code> → <code>~/.claude/skills</code>…</p>
      </div>
      <div className="panel">
        <div className="panel-head">
          <div className="panel-title grow">已发现 · {snapshot.skills.length}</div>
          <button type="button" className="btn btn-sm" onClick={() => void reload()}>刷新</button>
        </div>
        <div className="tbl-wrap">
          <table className="tbl">
            <thead><tr><th>名称</th><th>说明</th><th>来源</th></tr></thead>
            <tbody>
              {snapshot.skills.length === 0 && <tr><td colSpan={3} className="tbl-empty">（还没有发现技能）</td></tr>}
              {snapshot.skills.map((s) => (
                <tr key={s.name}>
                  <td className="mono">{s.name}</td>
                  <td>{s.description || '—'}</td>
                  <td className="mono">{s.path ? <span className="path-cell" title={s.path}><FileIcon path={s.path} /><span>{s.path}</span></span> : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </>
  )
}

// ---------- 权限与审批 ----------

export function PermSection({ ctx }: { ctx: SectionCtx }) {
  const { draft, set, snapshot } = ctx
  return (
    <>
      <div className="set-head">
        <h2>权限与审批</h2>
        <p className="set-sub">对应 <code>approval_mode</code>、<code>permission_profile</code>、<code>role_permissions</code>、<code>workspace_permissions</code>。</p>
      </div>

      <div className="panel">
        <div className="panel-title">审批模式</div>
        <Field label="approval_mode" hint="manual 会弹审批卡片；auto 下需要审批的调用一律放行（forbidden 拒绝）。">
          <Seg
            value={draft.approval_mode}
            options={[{ value: 'manual', label: 'manual（询问用户）' }, { value: 'auto', label: 'auto（无人值守）' }]}
            onChange={(v) => set('approval_mode', v)}
          />
        </Field>
        <Field label="权限画像 permission_profile" hint="留空则跟随 approval_mode。full 等于放行所有工具，谨慎使用。">
          <Seg
            value={draft.permission_profile}
            options={[{ value: '', label: '跟随' }, ...PERMISSION_OPTIONS]}
            onChange={(v) => set('permission_profile', v)}
          />
        </Field>
      </div>

      <div className="panel">
        <div className="panel-title">按角色覆盖（role_permissions）</div>
        <KvTable
          rows={draft.role_permissions} onChange={(next) => set('role_permissions', next)}
          keyLabel="角色" valueLabel="权限画像" keyPlaceholder="ops"
          valueOptions={PERMISSION_OPTIONS} addLabel="添加"
        />
      </div>

      <div className="panel">
        <div className="panel-title">按工作区覆盖（workspace_permissions）</div>
        <KvTable
          rows={draft.workspace_permissions} onChange={(next) => set('workspace_permissions', next)}
          keyLabel="工作区路径" valueLabel="权限画像" keyPlaceholder="/srv/prod"
          valueOptions={PERMISSION_OPTIONS} addLabel="添加"
        />
      </div>

      <div className="panel">
        <div className="switch-row">
          <div className="txt"><b>审计日志 audit_log</b><span>写入 <code>&lt;data_dir&gt;/audit.jsonl</code>，设为 off 关闭（改动需重启）。当前 data_dir：<code>{snapshot.data_dir}</code></span></div>
          <Switch on={draft.audit_enabled} onChange={(v) => set('audit_enabled', v)} label="审计日志" />
        </div>
        <div className="switch-row">
          <div className="txt"><b>工具链埋点 telemetry</b><span>写入 <code>&lt;data_dir&gt;/traces/toolchain.jsonl</code>（改动需重启）。</span></div>
          <Switch on={draft.telemetry_enabled} onChange={(v) => set('telemetry_enabled', v)} label="工具链埋点" />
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
        <h2>上下文与记忆</h2>
        <p className="set-sub">对应 <code>max_steps</code>、<code>memory_window</code>、<code>auto_compact</code>、<code>compact_ratio</code>、<code>compress_threshold</code>。其中 max_steps / memory_window / compress_threshold 改动需重启。</p>
      </div>
      <div className="panel">
        <div className="panel-title">自动压缩</div>
        <div className="switch-row">
          <div className="txt"><b>auto_compact</b><span>上下文占用达到 compact_ratio × context_window 时，把历史中段压成摘要，保留头部锚点与最近对话。</span></div>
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
          <div className="field-hint">{Number(ratio).toFixed(2)} ≈ {Math.round(ctxWindow / 1000)}k 上下文在 ~{Math.round((ctxWindow * ratio) / 1000)}k 时触发压缩。</div>
        </div>
        <div className="grid-2">
          <Field label="memory_window" hint="历史消息条数窗口。">
            <input className="input mono" type="number" value={draft.memory_window} onChange={(e) => set('memory_window', Number(e.target.value) || 0)} />
          </Field>
          <Field label="compress_threshold" hint="0 = 按真实 context_window − reserve_tokens 自动计算。">
            <input className="input mono" type="number" value={draft.compress_threshold} onChange={(e) => set('compress_threshold', Number(e.target.value) || 0)} />
          </Field>
        </div>
      </div>
      <div className="panel">
        <div className="panel-title">单轮步数上限</div>
        <Field label="max_steps" hint="0 = 不限制（默认）。">
          <input className="input mono" type="number" style={{ maxWidth: 180 }} value={draft.max_steps} onChange={(e) => set('max_steps', Number(e.target.value) || 0)} />
        </Field>
        <div className="field-hint">当前运行时：data_dir <code>{snapshot.data_dir}</code></div>
      </div>
    </>
  )
}

// ---------- MCP 与 Hooks ----------

const HOOK_EVENTS = ['before_tool', 'after_tool', 'before_approval', 'session_start', 'session_end']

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
        <h2>MCP 与 Hooks</h2>
        <p className="set-sub">对应 <code>[[mcp_servers]]</code> 与 <code>[[hooks]]</code>；项目级 MCP 放在 <code>.mjt/.mcp.json</code>（需先 trust）。改动保存后需重启服务生效。</p>
      </div>
      <div className="panel">
        <div className="panel-head">
          <div className="panel-title grow">MCP 服务器</div>
          <button type="button" className="btn btn-sm" onClick={() => set('mcp_servers', [...servers, { name: '', command: '', args: [] }])}><Plus /> 添加 server</button>
        </div>
        <div className="tbl-wrap">
          <table className="tbl">
            <thead><tr><th>name</th><th>command</th><th>args（空格分隔）</th><th className="ta-r" /></tr></thead>
            <tbody>
              {servers.length === 0 && <tr><td colSpan={4} className="tbl-empty">（未配置 MCP 服务器）</td></tr>}
              {servers.map((s, i) => (
                <tr key={i}>
                  <td><input className="input mono" value={s.name} onChange={(e) => patchServer(i, { name: e.target.value })} /></td>
                  <td><input className="input mono" value={s.command} onChange={(e) => patchServer(i, { command: e.target.value })} /></td>
                  <td><input className="input mono" value={(s.args || []).join(' ')} onChange={(e) => patchServer(i, { args: e.target.value.split(/\s+/).filter(Boolean) })} /></td>
                  <td className="ta-r"><button type="button" className="btn btn-xs" onClick={() => set('mcp_servers', servers.filter((_, idx) => idx !== i))}>删除</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      <div className="panel">
        <div className="panel-head">
          <div className="panel-title grow">生命周期 Hooks</div>
          <button type="button" className="btn btn-sm" onClick={() => set('hooks', [...hooks, { name: '', event: 'before_tool', command: '', timeout_seconds: 10, fail_closed: false }])}><Plus /> 添加 hook</button>
        </div>
        <div className="tbl-wrap">
          <table className="tbl">
            <thead><tr><th>name</th><th>event</th><th>command</th><th>timeout</th><th>fail_closed</th><th className="ta-r" /></tr></thead>
            <tbody>
              {hooks.length === 0 && <tr><td colSpan={6} className="tbl-empty">（未配置 hooks）</td></tr>}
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
                  <td className="ta-r"><button type="button" className="btn btn-xs" onClick={() => set('hooks', hooks.filter((_, idx) => idx !== i))}>删除</button></td>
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
        <h2>规则</h2>
        <p className="set-sub">全局规则 <code>{rules.global_path}</code> 对所有项目生效；项目规则在 <code>.mjt/AGENTS.md</code>，需要 trust 后才加载。</p>
      </div>
      <div className="panel">
        <div className="panel-title">全局规则（AGENTS.md）</div>
        <textarea
          className="textarea rules-text" rows={10} value={rulesText}
          onChange={(e) => setRulesText(e.target.value)}
          placeholder="# 全局规则…"
        />
        <div className="field-hint" style={{ marginTop: 6 }}>保存在 <code>{rules.global_path}</code>；随「保存并应用」一起写入。</div>
      </div>
      <div className="panel">
        <div className="switch-row">
          <div className="txt">
            <b>trust_project</b>
            <span>信任当前项目，加载 <code>.mjt/AGENTS.md</code> 与 <code>.majortom/rules/*.md</code>（等价 <code>/trust on</code>）。当前工作区 <code>{rules.project_root}</code>。</span>
          </div>
          <Switch on={trusted} onChange={setTrusted} label="trust_project" />
        </div>
        <div className="switch-row">
          <div className="txt">
            <b>项目规则 · {rules.project_path}</b>
            <span>{trusted ? (rules.project_content ? '已信任并加载' : '已信任，但文件尚不存在') : `未信任，暂不生效${(rules.untrusted || []).length ? `：${(rules.untrusted || []).join('、')}` : ''}`}</span>
          </div>
          <button type="button" className="btn btn-sm" onClick={() => onCommand('/init')}>运行 /init 生成</button>
        </div>
        {trusted && rules.project_content && (
          <pre className="src-preview" style={{ marginTop: 10 }}>{rules.project_content}</pre>
        )}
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
        <h2>关于</h2>
        <p className="set-sub">路径与版本信息；配置以文件为准，界面只是它的一个编辑器。</p>
      </div>
      <div className="panel">
        <div className="tbl-wrap">
          <table className="tbl">
            <tbody>
              <tr><th>配置文件</th><td className="mono"><span className="path-cell"><FileIcon path={snapshot.config_path} /><span>{snapshot.config_path}</span></span></td></tr>
              <tr><th>主目录</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.home}</span></span></td></tr>
              <tr><th>数据目录</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.data_dir}</span></span></td></tr>
              <tr><th>工作区</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.workspace}</span></span></td></tr>
              <tr><th>角色目录</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.home}/roles/</span></span></td></tr>
              <tr><th>技能目录</th><td className="mono"><span className="path-cell"><FolderIcon /><span>{snapshot.home}/skills/</span></span></td></tr>
              <tr><th>版本</th><td className="mono">majortom {snapshot.version}</td></tr>
            </tbody>
          </table>
        </div>
      </div>
      <div className="panel">
        <details className="adv" open>
          <summary>config.toml 预览（当前草稿；保存后才写入）</summary>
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
  lines.push(`api_key = ${q(s.api_key_set ? '…（已配置，不回显）' : '')}`)
  lines.push(`model = ${q(s.model)}`)
  if (s.reasoning_effort) lines.push(`reasoning_effort = ${q(s.reasoning_effort)}`)
  lines.push(`max_steps = ${s.max_steps}`)
  lines.push(`approval_mode = ${q(s.approval_mode)}`)
  if (s.permission_profile) lines.push(`permission_profile = ${q(s.permission_profile)}`)
  lines.push(`auto_compact = ${s.auto_compact}`)
  lines.push(`compact_ratio = ${s.compact_ratio}`)
  lines.push(`memory_window = ${s.memory_window}`)
  lines.push(`compress_threshold = ${s.compress_threshold}`)
  lines.push(`context_window = ${s.context_window}`)
  lines.push(`max_tokens = ${s.max_tokens}`)
  lines.push(`reserve_tokens = ${s.reserve_tokens}`)
  lines.push(`audit_log = ${q(s.audit_enabled ? '' : 'off')}`)
  lines.push(`telemetry = ${q(s.telemetry_enabled ? 'on' : 'off')}`)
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
