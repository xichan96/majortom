import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Brain, BrainCircuit, Info, Plug, ScrollText, Settings2, ShieldCheck, Sparkles, UserRound, type LucideIcon,
} from 'lucide-react'
import { fetchSettings, saveSettings } from '../../api'
import { setLang, t } from '../../i18n'
import type { SettingsPayload, SettingsSnapshot } from '../../types'
import {
  AboutSection, CtxSection, ExtSection, GeneralSection, LlmSection, PermSection, RolesSection, RulesSection,
  SkillsSection, type SectionCtx,
} from './sections'

interface Props {
  open: boolean
  onClose: () => void
  onCommand: (text: string) => void
  onSaved?: (snapshot: SettingsSnapshot) => void
  /** 打开时定位到的分区（如输入框 @角色 弹层直达「角色」）。 */
  section?: SectionKey
}

type SectionKey = 'llm' | 'roles' | 'skills' | 'perm' | 'ctx' | 'ext' | 'rules' | 'general' | 'about'

const NAV: { group: string; items: { key: SectionKey; label: string; icon: LucideIcon }[] }[] = [
  { group: '核心', items: [
    { key: 'llm', label: '模型与 LLM', icon: BrainCircuit },
    { key: 'roles', label: '角色', icon: UserRound },
    { key: 'skills', label: '技能', icon: Sparkles },
  ] },
  { group: '运行', items: [
    { key: 'perm', label: '权限与审批', icon: ShieldCheck },
    { key: 'ctx', label: '上下文与记忆', icon: Brain },
  ] },
  { group: '扩展', items: [
    { key: 'ext', label: 'MCP 与 Hooks', icon: Plug },
    { key: 'rules', label: '规则', icon: ScrollText },
  ] },
  { group: '系统', items: [
    { key: 'general', label: '通用', icon: Settings2 },
    { key: 'about', label: '关于', icon: Info },
  ] },
]

/** 导航文案按当前语言取词：NAV 里的中文原文就是词条 key。 */
function localizedNav() {
  return NAV.map((g) => ({
    group: t(g.group),
    items: g.items.map((it) => ({ ...it, label: t(it.label) })),
  }))
}

/** editablePatch 从草稿里挑出 PUT 可接受的字段，并与已保存的快照对比，只发送真正的改动。 */
export function editablePatch(draft: SettingsPayload, saved: SettingsPayload | null): Record<string, unknown> {
  const patch: Record<string, unknown> = {}
  if (!saved) return patch
  const eq = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
  const fields: (keyof SettingsPayload)[] = [
    'provider', 'base_url', 'model', 'reasoning_effort', 'show_thinking', 'context_window', 'max_tokens', 'reserve_tokens',
    'max_steps', 'memory_window', 'compress_threshold', 'auto_compact', 'compact_ratio',
    'models', 'model_aliases', 'approval_mode', 'permission_profile', 'role_permissions',
    'workspace_permissions', 'permission_presets', 'default_permission_preset',
    'permission_skip_confirmations', 'mcp_servers', 'hooks', 'audit_enabled', 'telemetry_enabled', 'language',
  ]
  for (const f of fields) {
    if (!eq(draft[f], saved[f])) patch[f] = draft[f]
  }
  if (draft.api_key && draft.api_key.trim()) patch.api_key = draft.api_key.trim()
  return patch
}

/** cloneSettings 深拷贝快照里的 settings，避免编辑草稿改到已保存基线。 */
export function cloneSettings(s: SettingsPayload): SettingsPayload {
  return JSON.parse(JSON.stringify(s)) as SettingsPayload
}

export function SettingsModal({ open, onClose, onCommand, onSaved, section: initialSection }: Props) {
  const [section, setSection] = useState<SectionKey>(initialSection || 'llm')
  const [snapshot, setSnapshot] = useState<SettingsSnapshot | null>(null)
  const [saved, setSaved] = useState<SettingsPayload | null>(null)
  const [draft, setDraft] = useState<SettingsPayload | null>(null)
  const [rulesText, setRulesText] = useState('')
  const [savedRules, setSavedRules] = useState('')
  const [trusted, setTrusted] = useState(false)
  const [savedTrusted, setSavedTrusted] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState('')
  const [saving, setSaving] = useState(false)
  const [toasts, setToasts] = useState<{ id: number; text: string; error?: boolean }[]>([])
  const [restartKeys, setRestartKeys] = useState<string[]>([])
  const modalRef = useRef<HTMLDivElement>(null)
  const toastSeq = useRef(0)
  // onSaved 通常是内联回调：用 ref 持住，避免它每次渲染都让 reload 换身份进而重复拉取。
  const onSavedRef = useRef(onSaved)
  onSavedRef.current = onSaved

  const toast = useCallback((text: string, error = false) => {
    const id = ++toastSeq.current
    setToasts((prev) => [...prev, { id, text, error }])
    window.setTimeout(() => setToasts((prev) => prev.filter((t) => t.id !== id)), 3200)
  }, [])

  const applySnapshot = useCallback((snap: SettingsSnapshot, resetDraft: boolean) => {
    setLang(snap.settings.language)
    setSnapshot(snap)
    if (resetDraft) {
      const base = cloneSettings(snap.settings)
      setSaved(base)
      setDraft(cloneSettings(base))
      setRulesText(snap.rules.global_content || '')
      setSavedRules(snap.rules.global_content || '')
      setTrusted(snap.rules.trusted)
      setSavedTrusted(snap.rules.trusted)
    }
  }, [])

  const reload = useCallback(async (preserveDraft = false) => {
    setLoading(true)
    setLoadError('')
    try {
      const snap = await fetchSettings()
      if (preserveDraft) {
        // 角色/技能页的「刷新」只刷新发现列表，不丢弃设置页里未保存的草稿。
        setLang(snap.settings.language)
        setSnapshot(snap)
        onSavedRef.current?.(snap)
      } else {
        applySnapshot(snap, true)
      }
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [applySnapshot])

  // 每次打开都重新拉取，保证看到的是服务端最新状态；同时定位到调用方指定的分区。
  useEffect(() => {
    if (!open) return
    if (initialSection) setSection(initialSection)
    void reload()
  }, [open, initialSection, reload])

  // Esc 关闭；打开时锁住页面滚动。
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        onClose()
      }
    }
    document.addEventListener('keydown', onKey)
    const prevOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.removeEventListener('keydown', onKey)
      document.body.style.overflow = prevOverflow
    }
  }, [open, onClose])

  const dirty = useMemo(() => {
    if (!saved || !draft) return false
    return Object.keys(editablePatch(draft, saved)).length > 0
      || rulesText !== savedRules
      || trusted !== savedTrusted
  }, [draft, saved, rulesText, savedRules, trusted, savedTrusted])

  const set = useCallback(<K extends keyof SettingsPayload>(key: K, value: SettingsPayload[K]) => {
    setDraft((prev) => (prev ? { ...prev, [key]: value } : prev))
  }, [])

  const ctx: SectionCtx | null = useMemo(() => {
    if (!draft || !snapshot) return null
    return {
      draft,
      snapshot,
      set,
      onCommand: (text: string) => { onClose(); onCommand(text) },
      toast,
      onSnapshot: (s: SettingsSnapshot) => {
        // 角色文件保存后只更新 snapshot 与基线里的角色列表，草稿里其它未保存的修改保留。
        setSnapshot(s)
        onSavedRef.current?.(s)
      },
      reload: () => reload(true),
    }
  }, [draft, snapshot, set, onClose, onCommand, toast, reload])

  const save = async () => {
    if (!draft || !saved) return
    const body = editablePatch(draft, saved)
    if (rulesText !== savedRules) body.rules_text = rulesText
    if (trusted !== savedTrusted) body.trust_project = trusted
    if (Object.keys(body).length === 0) return
    setSaving(true)
    setRestartKeys([])
    try {
      const res = await saveSettings(body)
      applySnapshot(res.snapshot, true)
      onSavedRef.current?.(res.snapshot)
      const keys = res.restart_required || []
      setRestartKeys(keys)
      const applied = res.applied || []
      if (keys.length > 0) {
        toast(t('已保存并应用；{keys} 需重启服务后生效', { keys: keys.join(', ') }))
      } else if (applied.length > 0 || res.saved) {
        toast(t('已保存并应用到当前会话'))
      }
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), true)
    } finally {
      setSaving(false)
    }
  }

  const discard = () => {
    if (!snapshot) return
    const base = cloneSettings(snapshot.settings)
    setDraft(cloneSettings(base))
    setRulesText(savedRules)
    setTrusted(savedTrusted)
  }

  if (!open) return null

  return (
    <div className="set-scrim" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <div className="set-modal" role="dialog" aria-modal="true" aria-label={t('设置')} ref={modalRef}>
        <nav className="m-nav set-nav">
          <div className="m-nav-head">
            <span className="eyebrow"><span className="logo-dot" /> majortom</span>
            <strong>{t('设置')}</strong>
          </div>
          {localizedNav().map((g) => (
            <div key={g.group}>
              <div className="nav-group">{g.group}</div>
              {g.items.map((it) => (
                <button
                  type="button"
                  key={it.key}
                  className={`set-nav-item${it.key === section ? ' on' : ''}`}
                  onClick={() => setSection(it.key)}
                >
                  <span className="ic"><it.icon aria-hidden="true" /></span>
                  <span>{it.label}</span>
                  {it.key === 'roles' && snapshot && <span className="cnt">{snapshot.roles.length}</span>}
                  {it.key === 'skills' && snapshot && <span className="cnt">{snapshot.skills.length}</span>}
                </button>
              ))}
            </div>
          ))}
        </nav>

        <div className="m-body">
          {loading && !ctx && <div className="set-placeholder">{t('正在加载设置…')}</div>}
          {loadError && !ctx && (
            <div className="set-placeholder error">
              <p>{loadError}</p>
              <button type="button" className="btn btn-sm" onClick={() => void reload()}>{t('重试')}</button>
            </div>
          )}
          {ctx && (
            <>
              {section === 'llm' && <LlmSection ctx={ctx} />}
              {section === 'roles' && <RolesSection ctx={ctx} />}
              {section === 'skills' && <SkillsSection ctx={ctx} />}
              {section === 'perm' && <PermSection ctx={ctx} />}
              {section === 'ctx' && <CtxSection ctx={ctx} />}
              {section === 'ext' && <ExtSection ctx={ctx} />}
              {section === 'rules' && (
                <RulesSection ctx={ctx} rulesText={rulesText} setRulesText={setRulesText} trusted={trusted} setTrusted={setTrusted} />
              )}
              {section === 'general' && <GeneralSection ctx={ctx} />}
              {section === 'about' && <AboutSection ctx={ctx} />}
            </>
          )}
        </div>

        <div className="m-foot">
          {dirty && (
            <div className="savebar show">
              <span className="dot-dirty" />
              <span>{t('有未保存的修改')}</span>
              <span className="spacer" />
              <button type="button" className="btn btn-sm btn-ghost" disabled={saving} onClick={discard}>{t('放弃')}</button>
              <button type="button" className="btn btn-sm btn-solid" disabled={saving} onClick={() => void save()}>
                {saving ? t('保存中…') : t('保存并应用')}
              </button>
            </div>
          )}
          {!dirty && (
            <>
              {restartKeys.length > 0 && (
                <span className="chip chip-amber">{t('需重启生效：{keys}', { keys: restartKeys.join(', ') })}</span>
              )}
              <span className="spacer" />
              <span className="field-hint">{t('Esc 关闭 · ⌘/Ctrl + , 打开')}</span>
            </>
          )}
        </div>

        <div className="set-toasts">
          {toasts.map((t) => (
            <div key={t.id} className={`toast${t.error ? ' error' : ''}`}>{t.text}</div>
          ))}
        </div>
      </div>
    </div>
  )
}
