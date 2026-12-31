import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { ArrowUp, Brain, Check, CornerDownLeft, Folder, Loader2, Paperclip, Settings, Square, X } from 'lucide-react'
import { fetchDirList } from '../api'
import { MAX_IMAGES_PER_MESSAGE, compressImageFile, splitDataUrl } from '../imageInput'
import { t } from '../i18n'
import type { Attachment, ComposerCommand, FileEntry, ModelInfo, NamedInfo, PermissionPreset, QueueItem } from '../types'
import { FolderIcon } from './FileIcon'

const COMMANDS: ComposerCommand[] = [
  { key: '/help', label: '帮助', hint: '显示可用命令', insert: '/help ' },
  { key: '/init', label: '项目初始化', hint: '分析仓库并生成 .mjt/AGENTS.md', insert: '/init ' },
  { key: '/skills', label: '技能列表', hint: '列出可用技能', insert: '/skills ' },
  { key: '/extensions', label: '扩展列表', hint: '列出已安装扩展与工具', insert: '/extensions ' },
  { key: '/roles', label: '角色列表', hint: '列出可用角色', insert: '/roles ' },
  { key: '/model', label: '切换模型', hint: '查看或切换模型', insert: '/model ' },
  { key: '/provider', label: '切换接口', hint: 'openai / anthropic', insert: '/provider ' },
  { key: '/reasoning', label: '推理强度', hint: 'off/low/medium/high/xhigh', insert: '/reasoning ' },
  { key: '/permission', label: '权限画像', hint: 'ro/ask/auto/yolo', insert: '/permission ' },
  { key: '/mode', label: '审批模式', hint: 'manual / auto', insert: '/mode ' },
  { key: '/plan', label: '计划模式', hint: 'status/show/on/off/approve/cancel', insert: '/plan ' },
  { key: '/agents', label: '子代理', hint: 'list / cancel', insert: '/agents ' },
  { key: '/tasks', label: '后台任务', hint: 'list / cancel', insert: '/tasks ' },
  { key: '/compact', label: '压缩上下文', hint: '[重点]', insert: '/compact ' },
  { key: '/summary', label: '压缩摘要', hint: 'clear 丢弃当前摘要', insert: '/summary ' },
  { key: '/config', label: '当前配置', hint: 'key 脱敏', insert: '/config ' },
  { key: '/usage', label: '用量统计', hint: '累计 token', insert: '/usage ' },
  { key: '/notes', label: '经验列表', hint: '已沉淀经验', insert: '/notes ' },
  { key: '/rules', label: '规则加载', hint: '全局/项目规则', insert: '/rules ' },
  { key: '/trust', label: '项目信任', hint: 'status/on/off', insert: '/trust ' },
  { key: '/cd', label: '切换目录', hint: '查看或切换工作目录', insert: '/cd ' },
  { key: '/clear', label: '清空会话', hint: '清空历史上下文', insert: '/clear ' },
]

/** 命令菜单文案按当前语言取词：COMMANDS 里的中文原文就是词条 key。 */
function localizedCommands(): ComposerCommand[] {
  return COMMANDS.map((c) => ({ ...c, label: t(c.label), hint: t(c.hint || '') }))
}

/** looksLikeSlashCommand 镜像服务端规则：/name 才是命令，/Users/me/a.txt 这类绝对路径是普通文本。 */
function looksLikeSlashCommand(text: string): boolean {
  if (!text.startsWith('/')) return false
  const head = text.split(/[ \t\n]/)[0]
  const body = head.slice(1)
  return body !== '' && !body.includes('/')
}

interface Props {
  disabled: boolean
  streaming: boolean
  ready: { models?: ModelInfo[]; roles?: NamedInfo[]; skills?: NamedInfo[]; model?: string; provider?: string; role?: string; approval_mode?: string; permission?: string; permission_preset?: string; permission_presets?: PermissionPreset[]; permission_skip_confirmations?: boolean; cwd?: string; context_tokens?: number; context_window?: number; usage?: string } | null
  queue: QueueItem[]
  onSend: (text: string, attachments: Attachment[]) => void
  onStop: () => void
  onCommand: (text: string) => void
  onRemoveQueued: (id: string) => void
  /** 直接切换审批模式（走 set_mode，不进对话记录）。 */
  onSetMode?: (mode: ApprovalMode) => void
  /** 切换权限预设（走 set_permission_preset，同时改 profile + 审批模式并持久化到会话）。 */
  onSetPreset?: (preset: string, confirm?: boolean) => void
  /** 打开设置弹窗并定位到角色分区（没有角色时从 @角色 弹层直达）。 */
  onOpenRoles?: () => void
  /** 打开设置弹窗并定位到模型分区（没有模型时从模型 chip 直达）。 */
  onOpenModels?: () => void
}

const RECENT_DIRS_KEY = 'majortom_recent_dirs'
const MAX_RECENT_DIRS = 6

/** parentDir returns the parent of an absolute path; the filesystem root is its own parent. */
export function parentDir(path: string): string {
  const trimmed = path.replace(/[/\\]+$/, '')
  if (!trimmed) return '/'
  const idx = Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'))
  if (idx <= 0) return '/'
  return trimmed.slice(0, idx)
}

/** cwdLabel is the short directory name shown on the composer pill. */
export function cwdLabel(cwd?: string): string {
  if (!cwd) return t('目录')
  const trimmed = cwd.replace(/[/\\]+$/, '')
  if (!trimmed) return '/'
  const idx = Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'))
  return idx >= 0 ? trimmed.slice(idx + 1) || '/' : trimmed
}

function loadRecentDirs(): string[] {
  try {
    const raw = localStorage.getItem(RECENT_DIRS_KEY)
    const list = raw ? (JSON.parse(raw) as unknown) : []
    return Array.isArray(list) ? list.filter((d): d is string => typeof d === 'string' && d !== '') : []
  } catch {
    return []
  }
}

function saveRecentDirs(dirs: string[]): void {
  try {
    localStorage.setItem(RECENT_DIRS_KEY, JSON.stringify(dirs))
  } catch {
    /* ignore quota / private-mode errors */
  }
}

// DirPicker 让用户逐级浏览文件系统来选工作目录，而不是只能手敲路径：
// 从当前目录（或输入框里的路径）出发，点目录进入，点「选择当前目录」确认。
function DirPicker({ start, onPick, onCancel }: { start: string; onPick: (dir: string) => void; onCancel: () => void }) {
  const [dir, setDir] = useState(start || '/')
  const [dirs, setDirs] = useState<FileEntry[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!dir) return
    let alive = true
    setLoading(true)
    void fetchDirList(dir)
      .then((listing) => {
        if (!alive) return
        setDirs(listing.entries.filter((e) => e.is_dir))
        setError('')
      })
      .catch((e) => {
        if (!alive) return
        setDirs([])
        setError(e instanceof Error ? e.message : String(e))
      })
      .finally(() => { if (alive) setLoading(false) })
    return () => { alive = false }
  }, [dir])

  const parent = parentDir(dir)
  return (
    <div className="cwd-picker">
      <div className="cwd-picker-head">
        <button type="button" className="pop-item cwd-picker-up" disabled={parent === dir} onClick={() => setDir(parent)} title={parent}>
          <span className="pop-key"><ArrowUp /></span>
          <span className="pop-label">{t('上级目录')}</span>
        </button>
        <button type="button" className="btn btn-sm btn-solid" onClick={() => onPick(dir)}>{t('选择当前目录')}</button>
      </div>
      <div className="cwd-picker-path" title={dir}><FolderIcon open /><span>{dir}</span></div>
      <div className="cwd-picker-list">
        {loading && <div className="field-hint">{t('加载中…')}</div>}
        {!loading && error && <div className="field-hint">{error}</div>}
        {!loading && !error && dirs.length === 0 && <div className="field-hint">{t('（无子目录）')}</div>}
        {!loading && !error && dirs.map((d) => (
          <button type="button" key={d.path} className="pop-item" onClick={() => setDir(d.path)} title={d.path}>
            <span className="pop-key"><FolderIcon /></span>
            <span className="pop-label">{d.name}</span>
          </button>
        ))}
      </div>
      <button type="button" className="pop-item" onClick={onCancel}>
        <span className="pop-key">×</span>
        <span className="pop-label">{t('取消浏览')}</span>
      </button>
    </div>
  )
}

// CwdPopover lets the user switch the session's working directory without leaving the web UI:
// type an absolute (or ~-relative) path, browse the filesystem, jump to the parent, or pick a
// recently used directory.
export function CwdPopover({ current, recents, onPick }: { current?: string; recents: string[]; onPick: (dir: string) => void }) {
  const [draft, setDraft] = useState(current || '')
  const [browsing, setBrowsing] = useState(false)
  useEffect(() => { setDraft(current || '') }, [current])
  useEffect(() => { setBrowsing(false) }, [current])
  const parent = current ? parentDir(current) : ''
  if (browsing) {
    return (
      <div className="popover cwd-popover">
        <div className="pop-group">{t('选择工作目录')}</div>
        <DirPicker start={draft.trim() || current || '/'} onPick={onPick} onCancel={() => setBrowsing(false)} />
      </div>
    )
  }
  return (
    <div className="popover cwd-popover">
      <div className="pop-group">{t('工作目录')}</div>
      <div className="cwd-current" title={current || ''}><FolderIcon open /><span>{current || t('（未知）')}</span></div>
      <form className="cwd-form" onSubmit={(e) => { e.preventDefault(); const v = draft.trim(); if (v) onPick(v) }}>
        <input
          className="cwd-input"
          value={draft}
          placeholder={t('绝对路径 或 ~/项目目录')}
          onChange={(e) => setDraft(e.target.value)}
        />
        <button type="submit" className="btn btn-sm btn-solid" disabled={!draft.trim()}>{t('切换')}</button>
      </form>
      <button type="button" className="pop-item" onClick={() => setBrowsing(true)}>
        <span className="pop-key"><FolderIcon open /></span>
        <span className="pop-label">{t('浏览选择目录…')}</span>
      </button>
      {current && parent !== current && (
        <button type="button" className="pop-item" onClick={() => onPick(parent)}>
          <span className="pop-key"><ArrowUp /></span>
          <span className="pop-label">{t('上级目录')}</span>
          <span className="pop-hint">{parent}</span>
        </button>
      )}
      {recents.filter((d) => d !== current).map((d) => (
        <button type="button" key={d} className="pop-item" onClick={() => onPick(d)}>
          <span className="pop-key"><FolderIcon /></span>
          <span className="pop-label">{d}</span>
        </button>
      ))}
    </div>
  )
}

export type ApprovalMode = 'manual' | 'auto'

// normalizeApprovalMode mirrors the TUI shift+tab cycle: only auto is special,
// empty / unknown values fall back to the safe manual.
export function normalizeApprovalMode(current?: string): ApprovalMode {
  return current === 'auto' ? 'auto' : 'manual'
}

// PermissionPresetSwitch 是权限预设 chip：点开列出内置 / 配置预设（ro / ask / auto / yolo …），
// 选中后走 set_permission_preset，一次把权限画像与审批模式都切过去并持久化到会话。
// 当前组合不匹配任何预设时，服务端已把它归到最接近的预设，chip 只显示预设名，
// 不再出现 "custom" 这类派生值。
// skipConfirm 对应 permission_skip_confirmations：开启后需确认的预设（yolo）直接切，
// 与服务端 SetPermissionPreset 的行为保持一致。
export function PermissionPresetSwitch({ current, presets, skipConfirm, onPick }: {
  current?: string
  presets?: PermissionPreset[]
  skipConfirm?: boolean
  onPick: (preset: string, confirm?: boolean) => void
}) {
  const [open, setOpen] = useState(false)
  // 需确认的预设（yolo）不直接切：先在 chip 内弹一层确认，确认后才带 confirm:true 下去。
  const [pending, setPending] = useState<PermissionPreset | null>(null)
  const list = presets || []
  if (!list.length) return null
  const active = (current || '').toLowerCase()
  const activePreset = list.find((p) => p.name === active) || list[0]
  const pick = (p: PermissionPreset) => {
    if (p.requires_confirmation && !skipConfirm) {
      setPending(p)
      return
    }
    setOpen(false)
    onPick(p.name, Boolean(p.requires_confirmation))
  }
  return (
    <div className="preset-switch">
      <button
        type="button"
        className="mode-chip preset"
        title={t('权限预设：一次切换权限画像与审批模式')}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => { setPending(null); setOpen((v) => !v) }}
      >
        <span className="dot" aria-hidden="true" />
        <span>{activePreset.label || activePreset.name}</span>
      </button>
      {open && pending && (
        <div className="popover preset-pop" role="alertdialog" aria-label={t('确认切换到 {name}', { name: pending.label || pending.name })}>
          <div className="pop-confirm">
            <b>{t('确认切换到 {name}？', { name: pending.label || pending.name })}</b>
            <span className="pop-hint">
              {pending.description || t('该预设会放行所有工具调用，请确认当前工作区可以承受。')}
            </span>
            <div className="row" style={{ marginTop: 8 }}>
              <button type="button" className="btn btn-sm btn-ghost" onClick={() => setPending(null)}>{t('取消')}</button>
              <button
                type="button"
                className="btn btn-sm btn-solid"
                onClick={() => { const p = pending; setPending(null); setOpen(false); onPick(p.name, true) }}
              >
                {t('确认切换')}
              </button>
            </div>
          </div>
        </div>
      )}
      {open && !pending && (
        <div className="popover preset-pop" role="menu">
          {list.map((p) => (
            <button
              type="button"
              key={p.name}
              role="menuitem"
              className="pop-item"
              onClick={() => pick(p)}
            >
              <span className="pop-key">{p.name === activePreset.name ? <Check /> : null}</span>
              <span className="pop-label">{p.label || p.name}</span>
              <span className="pop-hint">{p.profile} · {p.approval_mode}{p.requires_confirmation ? ` · ${t('需确认')}` : ''}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

// ApprovalModeSwitch 是发送按钮左侧的审批模式 chip（方案 A：动作带最右）。
// 它是「这条消息发出去后 agent 能不能自己动手」的最后一道确认，所以紧邻发送按钮；
// 点击直接切 manual ↔ auto，不发 /mode 命令、不在对话里留消息。
// 预设 chip 已经同时携带 profile + approval_mode，所以这里只在当前组合
// 确实偏离预设（服务端回传的 permission_preset 与 approval_mode 不一致）时才显示，
// 避免文案与预设 chip 重复。
export function ApprovalModeSwitch({ current, onPick }: { current?: string; onPick: (mode: ApprovalMode) => void }) {
  const active = normalizeApprovalMode(current)
  const next: ApprovalMode = active === 'auto' ? 'manual' : 'auto'
  return (
    <button
      type="button"
      role="switch"
      aria-checked={active === 'auto'}
      className={`mode-chip${active === 'auto' ? ' auto' : ''}`}
      title={active === 'auto'
        ? t('审批模式：auto（allow / prompt 自动执行，forbidden 拒绝）· 点击切回 manual')
        : t('审批模式：manual（prompt / forbidden 需人工确认）· 点击切到 auto')}
      onClick={() => onPick(next)}
    >
      <span className="dot" aria-hidden="true" />
      <span>{active}</span>
    </button>
  )
}

export function Composer({ disabled, streaming, ready, queue, onSend, onStop, onCommand, onRemoveQueued, onSetMode, onSetPreset, onOpenRoles, onOpenModels }: Props) {
  const [text, setText] = useState('')
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const [menuIdx, setMenuIdx] = useState(0)
  const [dismissed, setDismissed] = useState<string | null>(null)
  const [pop, setPop] = useState<'model' | 'role' | 'cwd' | null>(null)
  const [recents, setRecents] = useState<string[]>(() => loadRecentDirs())
  const [attaching, setAttaching] = useState(false)
  const areaRef = useRef<HTMLTextAreaElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  const cwd = ready?.cwd || ''
  // 预设 chip 已经同时显示 profile 与 approval_mode；只有当前预设的 approval_mode
  // 与 ready.approval_mode 不一致（例如 /mode 手动改过）时才补上审批模式 chip。
  const activePreset = (ready?.permission_presets || []).find((p) => p.name === (ready?.permission_preset || '').toLowerCase())
  const showApprovalMode = !activePreset || (activePreset.approval_mode || '') !== (ready?.approval_mode || '')
  // Remember every directory the session has been in so the popover offers quick jumps back.
  useEffect(() => {
    if (!cwd) return
    setRecents((prev) => {
      if (prev[0] === cwd) return prev
      const next = [cwd, ...prev.filter((d) => d !== cwd)].slice(0, MAX_RECENT_DIRS)
      saveRecentDirs(next)
      return next
    })
  }, [cwd])

  const pickCwd = (dir: string) => {
    setPop(null)
    onCommand(`/cd ${dir}`)
  }

  useEffect(() => {
    const el = areaRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = Math.min(el.scrollHeight, 190) + 'px'
  }, [text])

  const suggestions = useMemo(() => {
    const raw = text
    if (!raw || /\s/.test(raw)) return [] as ComposerCommand[]
    if (raw.startsWith('/')) {
      const q = raw.toLowerCase()
      const out: ComposerCommand[] = []
      for (const s of ready?.skills || []) out.push({ key: '/' + s.name, label: s.description || t('技能'), hint: t('技能'), insert: '/' + s.name + ' ' })
      for (const c of localizedCommands()) out.push(c)
      return out.filter((c) => c.key.toLowerCase().startsWith(q)).slice(0, 12)
    }
    if (raw.startsWith('@')) {
      const q = raw.slice(1).toLowerCase()
      return (ready?.roles || []).filter((r) => r.name.toLowerCase().includes(q)).map((r) => ({ key: '@' + r.name, label: r.description || t('角色'), hint: t('角色'), insert: '@' + r.name + ' ' }))
    }
    return []
  }, [text, ready])

  const showMenu = suggestions.length > 0 && dismissed !== text
  useEffect(() => { setMenuIdx(0) }, [text])

  const pick = (c: ComposerCommand) => {
    setText(c.insert)
    setDismissed(null)
    areaRef.current?.focus()
  }

  const submit = () => {
    const value = text.trim()
    if (!value) return
    if (streaming) {
      onSend(value, attachments)
      setText(''); setAttachments([])
      return
    }
    if (value === '/exit') return
    if (value.startsWith('!')) onCommand('!' + value.slice(1).trim())
    else if (value.startsWith('/') && looksLikeSlashCommand(value)) onCommand(value)
    else onSend(value, attachments)
    setText(''); setAttachments([])
  }

  const handleKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (showMenu) {
      if (e.key === 'ArrowDown') { e.preventDefault(); setMenuIdx((i) => Math.min(i + 1, suggestions.length - 1)); return }
      if (e.key === 'ArrowUp') { e.preventDefault(); setMenuIdx((i) => Math.max(i - 1, 0)); return }
      if (e.key === 'Tab' || e.key === 'Enter') { e.preventDefault(); pick(suggestions[Math.min(menuIdx, suggestions.length - 1)]); return }
      if (e.key === 'Escape') { e.preventDefault(); setDismissed(text); return }
    }
    if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); submit() }
  }

  const addImages = async (files: FileList | File[]) => {
    setAttaching(true)
    try {
      for (const f of Array.from(files)) {
        if (!f.type.startsWith('image/')) continue
        try {
          const dataUrl = await compressImageFile(f)
          const next = splitDataUrl(dataUrl, f.type)
          setAttachments((prev) =>
            prev.length >= MAX_IMAGES_PER_MESSAGE ? prev : [...prev, next],
          )
        } catch {
          // 压缩失败（太大/解码失败）静默跳过：不让一次坏文件打断输入。
        }
      }
    } finally {
      setAttaching(false)
    }
  }

  return (
    <div className="agent-composer" id="composer">
      <div className="composer-queue">
        {queue.map((q) => (
          <span className="queue-chip" key={q.id}>
            <span>{t('排队：')}{q.text}</span>
            <button type="button" onClick={() => onRemoveQueued(q.id)} title={t('移除')} aria-label={t('移除')}><X /></button>
          </span>
        ))}
      </div>
      <div className="composer-attachments">
        {attachments.map((a, i) => (
          <span className="attach-chip" key={i}>
            <img src={`data:${a.mime_type};base64,${a.data}`} alt="" />
            <button type="button" onClick={() => setAttachments((prev) => prev.filter((_, idx) => idx !== i))} title={t('移除')} aria-label={t('移除')}><X /></button>
          </span>
        ))}
      </div>
      {/* 方案 A · 上下文带：会话级只读状态（模型 / 角色 / 工作目录），与输入和动作分层 */}
      <div className="composer-context">
        <button
          type="button"
          className="context-chip"
          title={ready?.model ? t('切换模型') : t('还没有模型，点击去设置里配置')}
          onClick={() => {
            if (ready?.model) setPop((p) => (p === 'model' ? null : 'model'))
            else onOpenModels?.()
          }}
        >
          <Brain aria-hidden="true" />
          <span className="context-chip-key">{ready?.model || t('模型')}</span>
        </button>
        <button type="button" className="context-chip" title={t('切换角色')} onClick={() => setPop((p) => (p === 'role' ? null : 'role'))}>
          <span className="context-chip-key">@{ready?.role || t('未选择角色')}</span>
        </button>
        <button
          type="button"
          className="context-chip"
          title={cwd ? t('当前工作目录：{dir}（点击切换）', { dir: cwd }) : t('切换工作目录')}
          onClick={() => setPop((p) => (p === 'cwd' ? null : 'cwd'))}
        >
          <Folder aria-hidden="true" />
          <span className="context-chip-key">{cwdLabel(cwd)}</span>
        </button>
      </div>
      {showMenu && (
        <div className="composer-command-menu">
          {suggestions.map((c, i) => (
            <button type="button" key={c.key + i} className={`pop-item${i === menuIdx ? ' active' : ''}`} onMouseEnter={() => setMenuIdx(i)} onClick={() => pick(c)}>
              <span className="pop-key">{c.key}</span>
              <span className="pop-label">{c.label}</span>
              <span className="pop-hint">{c.hint}</span>
            </button>
          ))}
        </div>
      )}
      <textarea
        ref={areaRef}
        className="composer-input"
        rows={1}
        value={text}
        disabled={disabled}
        placeholder={t('输入消息；/ 命令与技能；@ 角色；! 执行 shell…')}
        onChange={(e) => { setText(e.target.value); setDismissed(null) }}
        onKeyDown={handleKey}
        onPaste={(e) => {
          const files = Array.from(e.clipboardData.files || []).filter((f) => f.type.startsWith('image/'))
          if (files.length) { e.preventDefault(); addImages(files) }
        }}
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          if (e.dataTransfer.files?.length) { e.preventDefault(); addImages(e.dataTransfer.files) }
        }}
      />
      {/* 方案 A · 动作带：高频动作（附件 / 审批模式 / 发送） */}
      <div className="composer-bar">
        <div className="composer-left">
          <button
            type="button"
            className="icon-btn sm composer-attach-btn"
            disabled={attaching}
            title={t('附加图片（可粘贴或拖拽）')}
            aria-label={attaching ? t('正在处理附件') : t('附加图片')}
            onClick={() => fileRef.current?.click()}
          >
            {attaching ? <Loader2 className="composer-spinner" /> : <Paperclip />}
          </button>
          <input ref={fileRef} type="file" accept="image/*" multiple hidden onChange={(e) => { if (e.target.files) addImages(e.target.files); e.target.value = '' }} />
        </div>
        <div className="composer-right">
          <span className="composer-hint">
            <CornerDownLeft />
            {streaming ? t('Enter 加入队列') : t('Enter 发送 · Shift+Enter 换行')}
          </span>
          <PermissionPresetSwitch
            current={ready?.permission_preset}
            presets={ready?.permission_presets}
            skipConfirm={ready?.permission_skip_confirmations}
            onPick={(preset, confirm) => { setPop(null); onSetPreset?.(preset, confirm) }}
          />
          {showApprovalMode && (
            <ApprovalModeSwitch
              current={ready?.approval_mode}
              onPick={(m) => { setPop(null); onSetMode?.(m) }}
            />
          )}
          {streaming ? (
            <button type="button" className="send-btn stop" title={t('中断当前任务')} aria-label={t('中断当前任务')} onClick={onStop}><Square fill="currentColor" strokeWidth={0} /></button>
          ) : (
            <button type="button" className="send-btn" title={t('发送')} aria-label={t('发送')} disabled={!text.trim()} onClick={submit}><ArrowUp strokeWidth={2.4} /></button>
          )}
        </div>
      </div>
      {pop === 'model' && (
        <div className="popover">
          {(['openai', 'anthropic'] as const).map((prov) => {
            const list = (ready?.models || []).filter((m) => m.provider === prov)
            if (!list.length) return null
            return (
              <div key={prov}>
                <div className="pop-group">{prov}</div>
                {list.map((m) => (
                  <button type="button" key={m.provider + m.id} className="pop-item" onClick={() => { setPop(null); onCommand(`/model ${m.provider} ${m.id}`) }}>
                    <span className="pop-key">{m.provider === ready?.provider && m.id === ready?.model ? <Check /> : null}</span>
                    <span className="pop-label">{m.id}</span>
                    <span className="pop-hint">{m.context_window ? `${Math.round(m.context_window / 1000)}k` : ''}{m.reasoning ? ` · ${t('推理')}` : ''}</span>
                  </button>
                ))}
              </div>
            )
          })}
        </div>
      )}
      {pop === 'role' && (
        <div className="popover">
          {(ready?.roles || []).length === 0 && (
            <div className="pop-group">{t('还没有角色，点击去设置里新建')}</div>
          )}
          {(ready?.roles || []).map((r) => (
            <button type="button" key={r.name} className="pop-item" onClick={() => { setPop(null); onCommand(`/role ${r.name}`) }}>
              <span className="pop-key">@{r.name}</span>
              <span className="pop-label">{r.description || ''}</span>
              {ready?.role === r.name && <span className="pop-hint">{t('当前')}</span>}
            </button>
          ))}
          {onOpenRoles && (
            <button type="button" className="pop-item" onClick={() => { setPop(null); onOpenRoles() }}>
              <span className="pop-key"><Settings /></span>
              <span className="pop-label">{t('在设置里管理角色…')}</span>
            </button>
          )}
        </div>
      )}
      {pop === 'cwd' && <CwdPopover current={cwd} recents={recents} onPick={pickCwd} />}
    </div>
  )
}
