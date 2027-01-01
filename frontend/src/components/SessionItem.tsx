import { useEffect, useRef, useState } from 'react'
import { MoreHorizontal, Pencil, RefreshCw, Trash2 } from 'lucide-react'
import { t } from '../i18n'
import type { SearchHighlight, SearchHit, SessionMeta } from '../types'

/** 会话在列表里显示的名字：用户重命名过就用 Title，否则回退到首条用户消息派生的预览。 */
export function sessionTitle(s: SessionMeta): string {
  return (s.Title || '').trim() || s.Preview || t('（无预览）')
}

function formatTime(s?: string): string {
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s.slice(0, 10)
  return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

interface SessionItemProps {
  s: SessionMeta
  active: boolean
  /** 全文检索命中：带上时在标题下渲染高亮片段，代替轮次元信息。 */
  hit?: SearchHit
  onOpen: (id: string) => void
  onRename: (id: string, title: string) => void
  onDelete: (id: string) => void
  /** 重新生成标题（POST /api/sessions/:id/title/refresh）。 */
  onRefreshTitle?: (id: string) => void
}

/**
 * 把命中片段按 UTF-16 高亮区间切成若干段。服务端返回的偏移就是 JavaScript 字符串下标，
 * 直接 slice 即可；区间越界或乱序时截断到片段长度，避免渲染出空段。
 */
function snippetParts(snippet: string, highlight?: SearchHighlight[]): { text: string; hit: boolean }[] {
  if (!highlight || highlight.length === 0) return [{ text: snippet, hit: false }]
  const ranges = [...highlight]
    .map((h) => ({ start: Math.max(0, Math.min(h.start, snippet.length)), end: Math.max(0, Math.min(h.end, snippet.length)) }))
    .filter((h) => h.end > h.start)
    .sort((a, b) => a.start - b.start)
  const parts: { text: string; hit: boolean }[] = []
  let at = 0
  for (const r of ranges) {
    if (r.start > at) parts.push({ text: snippet.slice(at, r.start), hit: false })
    if (r.start > at || parts.length === 0 || !parts[parts.length - 1].hit) {
      parts.push({ text: snippet.slice(r.start, r.end), hit: true })
    }
    at = Math.max(at, r.end)
  }
  if (at < snippet.length) parts.push({ text: snippet.slice(at), hit: false })
  return parts
}

/** 侧边栏里的单条会话：整行点击打开，右侧「⋯」菜单里放重命名与删除（删除仍需二次确认）。 */
export function SessionItem({ s, active, hit, onOpen, onRename, onDelete, onRefreshTitle }: SessionItemProps) {
  const id = s.ID || ''
  const [menuOpen, setMenuOpen] = useState(false)
  // 列表是滚动容器，靠近底部时菜单向下会被裁掉，改为向上展开。
  const [menuUp, setMenuUp] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState('')
  const rootRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  // Esc 取消重命名时置位：随后的 blur 不能再把旧草稿提交上去。
  const escapedRef = useRef(false)

  useEffect(() => {
    if (!menuOpen) return
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setMenuOpen(false)
        setConfirming(false)
      }
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      setMenuOpen(false)
      setConfirming(false)
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [menuOpen])

  useEffect(() => {
    if (!editing) return
    const el = inputRef.current
    if (!el) return
    el.focus()
    el.select()
  }, [editing])

  const closeMenu = () => {
    setMenuOpen(false)
    setConfirming(false)
  }

  const toggleMenu = () => {
    if (menuOpen) {
      closeMenu()
      return
    }
    const rect = rootRef.current?.getBoundingClientRect()
    if (rect) {
      const below = window.innerHeight - rect.bottom
      setMenuUp(below < 110 && rect.top > below)
    }
    setConfirming(false)
    setMenuOpen(true)
  }

  const startRename = () => {
    escapedRef.current = false
    setDraft(s.Title || s.Preview || '')
    closeMenu()
    setEditing(true)
  }

  const commitRename = () => {
    if (escapedRef.current) {
      escapedRef.current = false
      setEditing(false)
      return
    }
    setEditing(false)
    const next = draft.trim()
    const current = (s.Title || s.Preview || '').trim()
    if (next === current) return
    onRename(id, next)
  }

  return (
    <div ref={rootRef} className={`session-item${active ? ' active' : ''}${menuOpen ? ' menu-open' : ''}`}>
      {editing ? (
        <input
          ref={inputRef}
          className="session-rename-input"
          value={draft}
          placeholder={s.Preview || t('会话名称')}
          aria-label={t('会话名称')}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commitRename}
          onKeyDown={(e) => {
            if (e.key === 'Enter') { e.preventDefault(); commitRename(); return }
            if (e.key === 'Escape') {
              e.preventDefault()
              escapedRef.current = true
              e.currentTarget.blur()
            }
          }}
        />
      ) : (
        <button type="button" className="session-open" onClick={() => onOpen(id)}>
          <span className="s-preview">{sessionTitle(s)}</span>
          {hit ? (
            <span className="s-snippet">
              {snippetParts(hit.snippet, hit.highlight).map((p, i) => (
                p.hit ? <mark key={i}>{p.text}</mark> : <span key={i}>{p.text}</span>
              ))}
            </span>
          ) : (
            <span className="s-meta"><span>{formatTime(s.Updated)}</span><span>{t('{n} 轮', { n: s.Turns || 0 })}</span></span>
          )}
        </button>
      )}
      <button
        type="button"
        className={`session-more${menuOpen ? ' open' : ''}`}
        title={t('更多操作')}
        aria-label={t('更多操作 {name}', { name: sessionTitle(s) })}
        aria-haspopup="menu"
        aria-expanded={menuOpen}
        onClick={toggleMenu}
      >
        <MoreHorizontal />
      </button>
      {menuOpen && (
        <div className={`session-menu${menuUp ? ' up' : ''}`} role="menu">
          <button type="button" role="menuitem" className="session-menu-item" onClick={startRename}>
            <Pencil /> {t('重命名')}
          </button>
          {onRefreshTitle && (
            <button
              type="button"
              role="menuitem"
              className="session-menu-item"
              onClick={() => { closeMenu(); onRefreshTitle(id) }}
            >
              <RefreshCw /> {t('刷新标题')}
            </button>
          )}
          {confirming ? (
            <button
              type="button"
              role="menuitem"
              className="session-menu-item danger confirming"
              onClick={() => { closeMenu(); onDelete(id) }}
            >
              {t('确认删除')}
            </button>
          ) : (
            <button
              type="button"
              role="menuitem"
              className="session-menu-item danger"
              onClick={() => setConfirming(true)}
            >
              <Trash2 /> {t('删除')}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
