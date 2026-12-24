import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import type { Attachment, ComposerCommand, ModelInfo, NamedInfo, QueueItem } from '../types'

const COMMANDS: ComposerCommand[] = [
  { key: '/help', label: '帮助', hint: '显示可用命令', insert: '/help ' },
  { key: '/init', label: '项目初始化', hint: '分析仓库并生成 .mjt/AGENTS.md', insert: '/init ' },
  { key: '/skills', label: '技能列表', hint: '列出可用技能', insert: '/skills ' },
  { key: '/roles', label: '角色列表', hint: '列出可用角色', insert: '/roles ' },
  { key: '/model', label: '切换模型', hint: '查看或切换模型', insert: '/model ' },
  { key: '/provider', label: '切换接口', hint: 'openai / anthropic', insert: '/provider ' },
  { key: '/reasoning', label: '推理强度', hint: 'off/low/medium/high/xhigh', insert: '/reasoning ' },
  { key: '/permission', label: '权限画像', hint: 'readonly/ask/auto/full', insert: '/permission ' },
  { key: '/mode', label: '审批模式', hint: 'manual / auto', insert: '/mode ' },
  { key: '/plan', label: '计划模式', hint: 'status/show/on/off/approve/cancel', insert: '/plan ' },
  { key: '/agents', label: '子代理', hint: 'list / cancel', insert: '/agents ' },
  { key: '/compact', label: '压缩上下文', hint: '[重点]', insert: '/compact ' },
  { key: '/config', label: '当前配置', hint: 'key 脱敏', insert: '/config ' },
  { key: '/usage', label: '用量统计', hint: '累计 token', insert: '/usage ' },
  { key: '/notes', label: '经验列表', hint: '已沉淀经验', insert: '/notes ' },
  { key: '/rules', label: '规则加载', hint: '全局/项目规则', insert: '/rules ' },
  { key: '/trust', label: '项目信任', hint: 'status/on/off', insert: '/trust ' },
  { key: '/clear', label: '清空会话', hint: '清空历史上下文', insert: '/clear ' },
]

interface Props {
  disabled: boolean
  streaming: boolean
  ready: { models?: ModelInfo[]; roles?: NamedInfo[]; skills?: NamedInfo[]; model?: string; provider?: string; role?: string; approval_mode?: string } | null
  queue: QueueItem[]
  onSend: (text: string, attachments: Attachment[]) => void
  onStop: () => void
  onCommand: (text: string) => void
  onRemoveQueued: (id: string) => void
}

const MAX_IMAGE_BYTES = 5 << 20

export function Composer({ disabled, streaming, ready, queue, onSend, onStop, onCommand, onRemoveQueued }: Props) {
  const [text, setText] = useState('')
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const [menuIdx, setMenuIdx] = useState(0)
  const [dismissed, setDismissed] = useState<string | null>(null)
  const [pop, setPop] = useState<'model' | 'role' | null>(null)
  const areaRef = useRef<HTMLTextAreaElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    const el = areaRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = Math.min(el.scrollHeight, 190) + 'px'
  }, [text])

  const suggestions = useMemo(() => {
    const t = text
    if (!t || /\s/.test(t)) return [] as ComposerCommand[]
    if (t.startsWith('/')) {
      const q = t.toLowerCase()
      const out: ComposerCommand[] = []
      for (const s of ready?.skills || []) out.push({ key: '/' + s.name, label: s.description || '技能', hint: '技能', insert: '/' + s.name + ' ' })
      for (const c of COMMANDS) out.push(c)
      return out.filter((c) => c.key.toLowerCase().startsWith(q)).slice(0, 12)
    }
    if (t.startsWith('@')) {
      const q = t.slice(1).toLowerCase()
      return (ready?.roles || []).filter((r) => r.name.toLowerCase().includes(q)).map((r) => ({ key: '@' + r.name, label: r.description || '角色', hint: '角色', insert: '@' + r.name + ' ' }))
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
    const t = text.trim()
    if (!t) return
    if (streaming) {
      onSend(t, attachments)
      setText(''); setAttachments([])
      return
    }
    if (t === '/exit') return
    if (t.startsWith('!')) onCommand('!' + t.slice(1).trim())
    else if (t.startsWith('/')) onCommand(t)
    else onSend(t, attachments)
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

  const addImages = (files: FileList | File[]) => {
    for (const f of Array.from(files)) {
      if (!f.type.startsWith('image/') || f.size > MAX_IMAGE_BYTES) continue
      const reader = new FileReader()
      reader.onload = () => {
        const url = String(reader.result)
        const idx = url.indexOf(',')
        if (idx < 0) return
        setAttachments((prev) => [...prev, { mime_type: f.type, data: url.slice(idx + 1) }])
      }
      reader.readAsDataURL(f)
    }
  }

  return (
    <div className="agent-composer" id="composer">
      <div className="composer-queue">
        {queue.map((q) => (
          <span className="queue-chip" key={q.id}>
            <span>排队：{q.text}</span>
            <button type="button" onClick={() => onRemoveQueued(q.id)} title="移除">×</button>
          </span>
        ))}
      </div>
      <div className="composer-attachments">
        {attachments.map((a, i) => (
          <span className="attach-chip" key={i}>
            <img src={`data:${a.mime_type};base64,${a.data}`} alt="" />
            <button type="button" onClick={() => setAttachments((prev) => prev.filter((_, idx) => idx !== i))} title="移除">×</button>
          </span>
        ))}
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
        placeholder="输入消息；/ 命令与技能；@ 角色；! 执行 shell…"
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
      <div className="composer-bar">
        <div className="composer-left">
          <button type="button" className="pill-btn" title="切换模型" onClick={() => setPop((p) => (p === 'model' ? null : 'model'))}>{ready?.model || '模型'}</button>
          <button type="button" className="pill-btn" title="切换角色" onClick={() => setPop((p) => (p === 'role' ? null : 'role'))}>@{ready?.role || 'ops'}</button>
          <button type="button" className="pill-btn subtle" title="当前审批模式" onClick={() => onCommand('/mode')}>{ready?.approval_mode || 'manual'}</button>
          <button type="button" className="icon-btn sm" title="附加图片" onClick={() => fileRef.current?.click()}>🖼</button>
          <input ref={fileRef} type="file" accept="image/*" multiple hidden onChange={(e) => { if (e.target.files) addImages(e.target.files); e.target.value = '' }} />
        </div>
        <div className="composer-right">
          <span className="composer-hint">{streaming ? 'Enter 加入队列 · 点击 ■ 中断' : 'Enter 发送 · Shift+Enter 换行'}</span>
          {streaming ? (
            <button type="button" className="send-btn stop" title="中断当前任务" onClick={onStop}>■</button>
          ) : (
            <button type="button" className="send-btn" title="发送" disabled={!text.trim()} onClick={submit}>↑</button>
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
                    <span className="pop-key">{m.provider === ready?.provider && m.id === ready?.model ? '✓' : ''}</span>
                    <span className="pop-label">{m.id}</span>
                    <span className="pop-hint">{m.context_window ? `${Math.round(m.context_window / 1000)}k` : ''}{m.reasoning ? ' · 推理' : ''}</span>
                  </button>
                ))}
              </div>
            )
          })}
        </div>
      )}
      {pop === 'role' && (
        <div className="popover">
          {(ready?.roles || []).map((r) => (
            <button type="button" key={r.name} className="pop-item" onClick={() => { setPop(null); onCommand(`/role ${r.name}`) }}>
              <span className="pop-key">@{r.name}</span>
              <span className="pop-label">{r.description || ''}</span>
              {ready?.role === r.name && <span className="pop-hint">当前</span>}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
