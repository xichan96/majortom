import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Check, Circle, CircleAlert, ListTodo, LoaderCircle, Moon, PanelLeftClose, PanelLeftOpen, PanelRight, Plus, Search, Settings, Sun, Target } from 'lucide-react'
import { createSession, deleteSession, fetchHistory, fetchSessions, fetchSettings, refreshSessionTitle, renameSession, searchSessions } from './api'
import { ApprovalCard } from './components/ApprovalCard'
import { Composer } from './components/Composer'
import { CopyMessageButton } from './components/CopyMessageButton'
import { Markdown } from './components/Markdown'
import { QuestionCard } from './components/QuestionCard'
import { SessionItem, sessionTitle } from './components/SessionItem'
import { SettingsModal } from './components/settings/SettingsModal'
import { ToolGroup } from './components/ToolGroup'
import { UsageBadge } from './components/UsageBadge'
import { mapHistory } from './history'
import { setLang, t } from './i18n'
import { groupTimeline } from './toolGroups'
import { InspectorPanel, type RightPanelTab } from './inspector/InspectorPanel'
import { InspectorResizer } from './inspector/InspectorResizer'
import { resizerEnabled } from './inspector/breakpoints'
import { toolIndexKey, type ToolIndex, type ToolIndexEntry } from './inspector/model'
import { useInspector } from './inspector/useInspector'
import { useInspectorLayout } from './inspector/useInspectorLayout'
import type { LiveRow, TraceMessage, TraceSubscribed } from './inspector/types'
import type {
  ApprovalReq, Attachment, GoalState, Item, QueueItem, QuestionReq, Ready, SearchHit, SessionMeta, TodoState,
} from './types'

let seq = 0
const uid = () => `m${Date.now()}_${++seq}`

// isSteerableChat mirrors the server rule: plain chat can be injected into a
// running turn; "!", "/" commands and "@role" need a turn boundary. Absolute
// paths such as /Users/me/a.txt are plain chat, not commands.
const looksLikeSlashCommand = (text: string) => {
  if (!text.startsWith('/')) return false
  const head = text.split(/[ \t\n]/)[0]
  const body = head.slice(1)
  return body !== '' && !body.includes('/')
}

const isSteerableChat = (text: string) => {
  if (text.startsWith('@') || text.startsWith('!')) return false
  return !text.startsWith('/') || text.startsWith('/dev') || !looksLikeSlashCommand(text)
}

/** 计划步骤状态图标：全部走 Lucide 线性描边，颜色跟随所在步骤状态。 */
function PlanStepIcon({ status }: { status?: string }) {
  if (status === 'completed') return <Check />
  if (status === 'in_progress') return <LoaderCircle className="plan-step-spin" />
  if (status === 'blocked') return <CircleAlert />
  return <Circle />
}

export default function App() {
  const [sessions, setSessions] = useState<SessionMeta[]>([])
  const [search, setSearch] = useState('')
  // 服务端全文检索结果：查询非空时以它为准，为空时退回本地元数据过滤。
	const [searchHits, setSearchHits] = useState<SearchHit[] | null>(null)
	const [searching, setSearching] = useState(false)
	// 只搜当前工作目录下的会话（服务端按 workspace 过滤）；默认关闭，搜全部会话。
	const [searchCurrentWorkspace, setSearchCurrentWorkspace] = useState(false)
  const [sid, setSid] = useState('')
  const [drawer, setDrawer] = useState(false)
  // 会话列表默认折叠：只有用户显式展开过（存储为 '0'）才默认打开。
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => {
    try { return localStorage.getItem('majortom_sidebar_collapsed') !== '0' } catch { return true }
  })
  const [isMobile, setIsMobile] = useState(() => (typeof window !== 'undefined' ? window.matchMedia('(max-width: 860px)').matches : false))
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [settingsSection, setSettingsSection] = useState<'llm' | 'roles' | 'skills' | 'perm' | 'ctx' | 'ext' | 'rules' | 'general' | 'about'>('llm')
  const [filesOpen, setFilesOpen] = useState(false)
  const [rightTab, setRightTab] = useState<RightPanelTab>('inspector')
  // 界面语言（config.toml 的 language）：启动时拉一次设置快照，保存后由设置弹窗回调更新。
  const [, setLangTick] = useState(0)
  const [theme, setTheme] = useState<'light' | 'dark'>(() => (document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light'))
  const [, setConn] = useState<'connecting' | 'open' | 'reconnecting'>('connecting')
  const [ready, setReady] = useState<Ready | null>(null)
  const [timeline, setTimeline] = useState<Item[]>([])
  const [streaming, setStreaming] = useState(false)
  const [approvals, setApprovals] = useState<ApprovalReq[]>([])
  const [questions, setQuestions] = useState<QuestionReq[]>([])
  const [goal, setGoal] = useState<GoalState | null>(null)
  const [todo, setTodo] = useState<TodoState | null>(null)
  const [queue, setQueue] = useState<QueueItem[]>([])
  const [toasts, setToasts] = useState<{ id: number; text: string; error?: boolean }[]>([])
  // 工具索引独立于 timeline：按 `${turnId}:${callId}` 建 Map，assistant_delta 不触发重算
  const [toolIndex, setToolIndex] = useState<ToolIndex>(() => new Map())

  const wsRef = useRef<WebSocket | null>(null)
  /** 记录已发送 subscribe_trace 的 WebSocket 实例：ready 每回合都会来一次，
   *  但连接级订阅跨回合持续，只需在每个新连接上订阅一次，避免每回合重建 epoch。 */
  const subscribedSocketRef = useRef<WebSocket | null>(null)
  const sidRef = useRef('')
  const sessionsRef = useRef<SessionMeta[]>([])
  sessionsRef.current = sessions
  const streamingRef = useRef(false)
  const queueRef = useRef<QueueItem[]>([])
  const retryRef = useRef(0)
  const timerRef = useRef<number | null>(null)
  const manualCloseRef = useRef(false)
  const retryInfoRef = useRef(0)
  const messagesRef = useRef<HTMLDivElement>(null)
  const stickRef = useRef(true)
  const handlerRef = useRef<(m: Record<string, unknown>) => void>(() => {})
  const connectSocketRef = useRef<(id: string) => void>(() => {})
  const toastSeq = useRef(0)
  const inspectorLayout = useInspectorLayout()
  // 右侧面板（工作区文件 / Inspector）合并为一个开关，打开后由 tab 切换。
  const rightPanelOpen = inspectorLayout.prefs.open || filesOpen
  const inspector = useInspector({ sessionId: sid, toolIndex, enabled: rightPanelOpen })
  const inspectorRef = useRef(inspector)
  inspectorRef.current = inspector

  useEffect(() => {
    let alive = true
    void fetchSettings()
      .then((snap) => {
        if (!alive) return
        setLang(snap.settings.language)
        setLangTick((n) => n + 1)
      })
      .catch(() => { /* 设置不可用时保持默认中文 */ })
    return () => { alive = false }
  }, [])

  const toast = useCallback((text: string, error = false) => {
    const id = ++toastSeq.current
    setToasts((prev) => [...prev, { id, text, error }])
    window.setTimeout(() => setToasts((prev) => prev.filter((t) => t.id !== id)), 3200)
  }, [])

  useEffect(() => {
    const mq = window.matchMedia('(max-width: 860px)')
    const onChange = () => setIsMobile(mq.matches)
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [])

  const sidebarOpen = isMobile ? drawer : !sidebarCollapsed
  const sidebarToggleLabel = sidebarOpen ? t('收起会话列表') : t('展开会话列表')
  const toggleSidebar = () => {
    if (isMobile) {
      setDrawer((v) => !v)
      return
    }
    setSidebarCollapsed((v) => {
      const next = !v
      try { localStorage.setItem('majortom_sidebar_collapsed', next ? '1' : '0') } catch { /* ignore */ }
      return next
    })
  }

  const setStreamingBoth = (v: boolean) => { streamingRef.current = v; setStreaming(v) }
  // 会话列表刷新后同步当前会话：新会话发完第一条消息才会进列表，这里让标题栏与列表立刻一致。
  const refreshSessions = useCallback(async () => {
    try { setSessions(await fetchSessions()) } catch { /* ignore */ }
  }, [])

  const transmit = useCallback((text: string, attachments: Attachment[]) => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) { toast(t('连接未就绪，无法发送'), true); return }
    setTimeline((prev) => [...prev, { kind: 'user', id: uid(), content: text, attachments: attachments.length ? attachments : undefined }])
    setStreamingBoth(true)
    if (text.startsWith('!')) {
      ws.send(JSON.stringify({ type: 'shell', text: text.slice(1).trim(), in_context: true }))
    } else if (text.startsWith('/') && looksLikeSlashCommand(text)) {
      ws.send(JSON.stringify({ type: 'command', text }))
    } else {
      ws.send(JSON.stringify({ type: 'chat', text, attachments: attachments.length ? attachments : undefined }))
    }
  }, [toast])

  const drainQueue = useCallback(() => {
    const next = queueRef.current[0]
    if (!next) return
    queueRef.current = queueRef.current.slice(1)
    setQueue(queueRef.current)
    transmit(next.text, next.attachments)
  }, [transmit])

  const handleSend = useCallback((text: string, attachments: Attachment[]) => {
    // While a turn is streaming, plain chat is sent right away so the server
    // can inject it into the running turn (mid-turn steering); commands, shell
    // and @role switches still wait in the local queue for the turn to finish.
    if (streamingRef.current && !isSteerableChat(text)) {
      const item: QueueItem = { id: uid(), text, attachments }
      queueRef.current = [...queueRef.current, item]
      setQueue(queueRef.current)
      return
    }
    transmit(text, attachments)
  }, [transmit])

  const handleCommand = useCallback((text: string) => {
    if (text.startsWith('!')) transmit(text, [])
    else transmit(text, [])
  }, [transmit])

  // 服务端消息分发：始终读取最新闭包
  handlerRef.current = (m) => {
    const type = String(m.type || '')
    if (type === 'ready') {
      const r = m as unknown as Ready
      setReady(r)
      retryRef.current = 0
      retryInfoRef.current = 0
      setConn('open')
      if (r.session_id) { sidRef.current = r.session_id; setSid(r.session_id); localStorage.setItem('majortom_sid', r.session_id) }
      setGoal(r.goal || null)
      setTodo(r.todo || null)
      // 回合仍在跑时服务端会紧跟着发一帧 turn_active，由它接管流式状态；
      // 所以只有空闲会话才把 streaming 收起来。
      if (!r.active_turn_id) {
        setStreamingBoth(false)
        setTimeline((prev) => prev.map((it) => ((it.kind === 'assistant' || it.kind === 'thinking') && it.streaming ? { ...it, streaming: false } : it)))
      }
      void refreshSessions()
      // Inspector：ready 后订阅该会话的 trace 广播（连接级订阅，跨回合持续）。
      // ready 在每回合结束也会重发；同一条连接只订阅一次。
      const ws = wsRef.current
      if (ws && subscribedSocketRef.current !== ws) {
        try {
          ws.send(JSON.stringify({ type: 'subscribe_trace' }))
          subscribedSocketRef.current = ws
        } catch { /* ignore */ }
      }
    } else if (type === 'trace_subscribed') {
      inspectorRef.current.handleTraceSubscribed(m as unknown as TraceSubscribed)
      void inspectorRef.current.refreshToolIndex().then((index) => {
        if (index.size > 0) setToolIndex(index)
      })
    } else if (type === 'trace' || type === 'turn_started') {
      inspectorRef.current.handleTraceMessage(m as unknown as TraceMessage)
    } else if (type === 'turn_active') {
      // 服务端在连接建立时告知该会话仍在跑的回合：刷新页面后重建流式状态，
      // 否则用户看到的是历史快照，后续 delta 会追加到一个不存在的流式条目上。
      const turnId = String(m.turn_id || '')
      const content = String(m.content || '')
      if (turnId) {
        setStreamingBoth(true)
        // 重放已产出的正文：历史快照里可能已经有这一段（服务端在回合中途
        // 就把消息写进了会话文件），所以先去掉重复的那条，再接上流式条目。
        setTimeline((prev) => {
          const last = prev[prev.length - 1]
          if (last && last.kind === 'assistant' && last.streaming) {
            return [...prev.slice(0, -1), { ...last, content: content || last.content }]
          }
          if (content) {
            const tail = last && last.kind === 'assistant' && last.content === content
            const base = tail ? prev.slice(0, -1) : prev
            return [...base, { kind: 'assistant', id: uid(), content, streaming: true }]
          }
          return prev
        })
      }
    } else if (type === 'event') {
      const kind = String(m.kind || '')
      const content = String(m.content || '')
      if (kind === 'assistant_delta') {
        // 新会话的第一条消息：服务端已把会话标记为更新，这里立刻刷新列表让它出现在侧边栏。
        if (!sessionsRef.current.some((s) => s.ID === sidRef.current)) void refreshSessions()
        setTimeline((prev) => {
          const last = prev[prev.length - 1]
          if (last && last.kind === 'assistant' && last.streaming) {
            return [...prev.slice(0, -1), { ...last, content: last.content + content }]
          }
          return [...prev, { kind: 'assistant', id: uid(), content, streaming: true }]
        })
      } else if (kind === 'thinking_delta') {
        // Thinking is kept in its own collapsed item so it never mixes into the
        // assistant body; the first delta of a segment creates the item.
        setTimeline((prev) => {
          const last = prev[prev.length - 1]
          if (last && last.kind === 'thinking' && last.streaming) {
            return [...prev.slice(0, -1), { ...last, content: last.content + content }]
          }
          return [...prev, { kind: 'thinking', id: uid(), content, streaming: true }]
        })
      } else if (kind === 'assistant') {
        setTimeline((prev) => {
          const last = prev[prev.length - 1]
          if (last && last.kind === 'assistant' && last.streaming) {
            return [...prev.slice(0, -1), { ...last, content, streaming: false }]
          }
          return [...prev, { kind: 'assistant', id: uid(), content }]
        })
      } else if (kind === 'notice') {
        setTimeline((prev) => [...prev, { kind: 'notice', id: uid(), content }])
      } else if (kind === 'tool_call') {
        const callId = String(m.tool_call_id || uid())
        const turnId = typeof m.turn_id === 'string' ? m.turn_id : undefined
        const args = typeof m.args === 'string' ? m.args : undefined
        const name = String(m.tool_name || 'tool')
        setTimeline((prev) => [...prev, {
          kind: 'tool', id: callId, name,
          summary: String(m.summary || ''), args,
          status: 'running', startedAt: Date.now(), turnId,
        }])
        if (turnId) {
          setToolIndex((prev) => {
            const next = new Map(prev)
            next.set(toolIndexKey(turnId, callId), { name, args, summary: String(m.summary || ''), status: 'running', startedAt: Date.now() })
            return next
          })
          const live: LiveRow = {
            turnId, kind: 'tool', key: callId, name,
            tsUs: Math.round(Date.now() * 1000), status: 'running', args, provisional: true,
          }
          inspectorRef.current.pushLive(live)
        }
      } else if (kind === 'tool_result') {
        const id = String(m.tool_call_id || '')
        const isErr = Boolean(m.is_error)
        const turnId = typeof m.turn_id === 'string' ? m.turn_id : undefined
        if (turnId) {
          setToolIndex((prev) => {
            const next = new Map(prev)
            const key = toolIndexKey(turnId, id)
            const prevEntry: ToolIndexEntry = next.get(key) ?? {}
            next.set(key, {
              ...prevEntry,
              name: String(m.tool_name || prevEntry.name || 'tool'),
              summary: String(m.summary || prevEntry.summary || ''),
              content,
              status: isErr ? 'failed' : 'completed',
              endedAt: Date.now(),
            })
            return next
          })
          inspectorRef.current.pushLive({
            turnId, kind: 'tool', key: id, name: String(m.tool_name || 'tool'),
            tsUs: Math.round(Date.now() * 1000), status: isErr ? 'error' : 'ok',
            content, provisional: true,
          })
        }
        setTimeline((prev) => {
          let found = false
          const next = prev.map((it) => {
            if (it.kind === 'tool' && it.id === id) {
              found = true
              return {
                ...it,
                name: String(m.tool_name || it.name),
                summary: String(m.summary || it.summary || ''),
                content,
                status: isErr ? 'failed' : 'completed',
                endedAt: Date.now(),
              } as Item
            }
            return it
          })
          if (found) return next
          return [...prev, { kind: 'tool', id: id || uid(), name: String(m.tool_name || 'tool'), summary: String(m.summary || ''), content, status: isErr ? 'failed' : 'completed' }]
        })
      } else if (kind === 'plan') {
        if (m.goal) setGoal(m.goal as GoalState)
      } else if (kind === 'todo') {
        if (m.todo) setTodo(m.todo as TodoState)
      } else if (kind === 'session_title') {
        // 标题由模型异步生成：只更新列表里对应会话的名字，不重拉整个列表。
        const sid = String(m.session_id || '')
        const title = String(m.content || '')
        if (sid && title) {
          setSessions((prev) => prev.map((s) => (s.ID === sid ? { ...s, Title: title } : s)))
        }
      } else if (kind === 'cleared') {
        setTimeline([])
        setGoal(null)
        setTodo(null)
      } else if (kind === 'shell_result') {
        setTimeline((prev) => [...prev, {
          kind: 'tool', id: uid(), name: String(m.tool_name || 'Bash'),
          summary: String(m.summary || '! shell'), content,
          status: m.is_error ? 'failed' : 'completed',
        }])
      }
    } else if (type === 'message') {
      const role = String(m.role || 'system')
      setTimeline((prev) => [...prev, { kind: 'notice', id: uid(), content: String(m.content || ''), error: role === 'error' }])
    } else if (type === 'done') {
      setStreamingBoth(false)
      setTimeline((prev) => prev.map((it) => ((it.kind === 'assistant' || it.kind === 'thinking') && it.streaming ? { ...it, streaming: false } : it)))
      void refreshSessions()
      drainQueue()
      // Inspector：done 不立刻取消 running 行，等 turn end summary（有界超时兜底）
      inspectorRef.current.handleDone(typeof m.turn_id === 'string' ? m.turn_id : undefined)
    } else if (type === 'approval_request') {
      setApprovals((prev) => [...prev, m as unknown as ApprovalReq])
      const turnId = typeof m.turn_id === 'string' ? m.turn_id : undefined
      if (turnId) {
        const callId = typeof m.call_id === 'string' && m.call_id ? m.call_id : ''
        inspectorRef.current.pushLive({
          turnId, kind: 'approval',
          key: callId || String(m.request_id || uid()),
          name: String(m.title || 'Approval'), tsUs: Math.round(Date.now() * 1000),
          status: 'running', provisional: true,
        })
      }
    } else if (type === 'question_request') {
      setQuestions((prev) => [...prev, m as unknown as QuestionReq])
      const turnId = typeof m.turn_id === 'string' ? m.turn_id : undefined
      if (turnId) {
        inspectorRef.current.pushLive({
          turnId, kind: 'approval', key: String(m.request_id || uid()),
          name: 'Question', tsUs: Math.round(Date.now() * 1000),
          status: 'running', provisional: true,
        })
      }
    }
  }

  connectSocketRef.current = (id: string) => {
    if (timerRef.current) { window.clearTimeout(timerRef.current); timerRef.current = null }
    const old = wsRef.current
    if (old) {
      manualCloseRef.current = true
      try { old.close() } catch { /* ignore */ }
      manualCloseRef.current = false
    }
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/api/v1/ws?session_id=${encodeURIComponent(id)}`)
    wsRef.current = ws
    setConn(retryRef.current > 0 ? 'reconnecting' : 'connecting')
    ws.onmessage = (ev) => {
      try { handlerRef.current(JSON.parse(String(ev.data))) } catch { /* ignore malformed frame */ }
    }
    ws.onclose = () => {
      if (wsRef.current !== ws) return
      if (manualCloseRef.current) return
      setConn('reconnecting')
      setStreamingBoth(false)
      // WS 断开：立即把 running 行标为未完成，重连后由 ready 流程刷新 / 快照恢复
      inspectorRef.current.handleSocketClosed()
      const delay = Math.min(15000, 1000 * Math.pow(2, retryRef.current++))
      timerRef.current = window.setTimeout(() => connectSocketRef.current(sidRef.current), delay)
    }
    ws.onerror = () => { /* onclose 会处理重连 */ }
  }

  const connectSession = useCallback(async (id: string) => {
    sidRef.current = id
    setSid(id)
    localStorage.setItem('majortom_sid', id)
    setTimeline([]); setApprovals([]); setQuestions([]); setGoal(null); setStreamingBoth(false)
    queueRef.current = []; setQueue([])
    stickRef.current = true
    try {
      const { messages } = await fetchHistory(id)
      if (sidRef.current === id) {
        const items = mapHistory(messages)
        setTimeline(items)
        // 工具索引：只收带 turnId 的条目（旧历史没有 turn_id，不猜测归属）
        const index: ToolIndex = new Map()
        for (const it of items) {
          if (it.kind !== 'tool' || !it.turnId) continue
          index.set(toolIndexKey(it.turnId, it.id), {
            name: it.name, args: it.args, content: it.content, summary: it.summary,
            status: it.status, startedAt: it.startedAt, endedAt: it.endedAt,
          })
        }
        setToolIndex(index)
      }
    } catch { /* ignore */ }
    connectSocketRef.current(id)
  }, [])

  useEffect(() => {
    let cancelled = false
    ;(async () => {
      try {
        const list = await fetchSessions()
        if (cancelled) return
        setSessions(list)
        let target = localStorage.getItem('majortom_sid') || ''
        if (!target || !list.some((s) => (s.ID || '') === target)) {
          target = list[0]?.ID || (await createSession())
        }
        if (!cancelled && target) void connectSession(target)
      } catch (e) {
        if (!cancelled) toast(e instanceof Error ? e.message : String(e), true)
      }
    })()
    return () => {
      cancelled = true
      manualCloseRef.current = true
      if (timerRef.current) window.clearTimeout(timerRef.current)
      try { wsRef.current?.close() } catch { /* ignore */ }
    }
  }, [connectSession, toast])

  useEffect(() => {
    if (!streaming) return
    const el = messagesRef.current
    if (el && stickRef.current) el.scrollTop = el.scrollHeight
  }, [timeline, streaming])

  useEffect(() => {
    const title = sessions.find((s) => s.ID === sid)
    const label = title ? sessionTitle(title) : ''
    document.title = `majortom · ${label || (sid ? t('会话 {id}', { id: sid }) : t('新会话'))}`
  }, [sessions, sid])

  // ⌘/Ctrl + , 打开设置（方案 C 居中模态）；Esc 的关闭由模态自己处理。
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key === ',') {
        e.preventDefault()
        setSettingsOpen((v) => !v)
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  // 查询非空时走服务端全文检索（snippet 命中正文），结果按 session_id 映射回列表项；
  // 服务端还没返回（或失败）时退回本地元数据过滤，保证输入过程不闪烁。
  useEffect(() => {
    const q = search.trim()
    if (!q) { setSearchHits(null); setSearching(false); return }
    let cancelled = false
    setSearching(true)
	    const timer = window.setTimeout(() => {
      searchSessions(q, undefined, 30, searchCurrentWorkspace ? 'current' : undefined)
        .then((res) => { if (!cancelled) setSearchHits(res.hits) })
        .catch(() => { if (!cancelled) setSearchHits(null) })
        .finally(() => { if (!cancelled) setSearching(false) })
    }, 180)
    return () => { cancelled = true; window.clearTimeout(timer) }
  }, [search, searchCurrentWorkspace])

  const searchHitById = useMemo(() => {
    const map = new Map<string, SearchHit>()
    for (const h of searchHits || []) map.set(h.session_id, h)
    return map
  }, [searchHits])

  const filteredSessions = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return sessions
    if (searchHits) {
      // 服务端命中是权威结果：按命中顺序展示，列表里还没有的会话（例如刚被别的进程写入）
      // 用命中自带的标题/预览补一条，避免搜到却点不开。
      return searchHits.map((h) => {
        const existing = sessions.find((s) => s.ID === h.session_id)
        if (existing) return existing
        return { ID: h.session_id, Title: h.title || '', Preview: h.preview || '', Updated: h.updated || '', Turns: 0 } as SessionMeta
      })
    }
    return sessions.filter((s) => `${s.ID} ${s.Title || ''} ${s.Preview}`.toLowerCase().includes(q))
  }, [sessions, search, searchHits])

  const curSession = sessions.find((s) => s.ID === sid)
  const curTitle = curSession ? sessionTitle(curSession) : (sid ? t('会话 {id}', { id: sid }) : t('新会话'))
  const nodes = useMemo(() => groupTimeline(timeline), [timeline])
  // 轮次还在进行时，最后一段工具轨迹保持「执行中」：工具间隙（等模型下一步）也不折叠，
  // 直到 done / ready 结束本轮才收起。
  const lastNode = nodes[nodes.length - 1]
  const liveToolsKey = streaming && lastNode?.type === 'tools' ? lastNode.key : ''

  const respondApproval = (requestId: string, allowed: boolean, scope: 'once' | 'session' | 'always') => {
    wsRef.current?.send(JSON.stringify({ type: 'approval_response', request_id: requestId, decision: { allowed, scope: allowed ? scope : 'once' } }))
    setApprovals((prev) => prev.filter((a) => a.request_id !== requestId))
  }
  const respondQuestion = (requestId: string, answers: Record<string, string>) => {
    wsRef.current?.send(JSON.stringify({ type: 'question_response', request_id: requestId, answers }))
    setQuestions((prev) => prev.filter((q) => q.request_id !== requestId))
  }
  const stop = () => { wsRef.current?.send(JSON.stringify({ type: 'interrupt' })) }
  const newSession = async () => {
    try {
      const id = await createSession()
      setDrawer(false)
      await connectSession(id)
    } catch (e) { toast(e instanceof Error ? e.message : String(e), true) }
  }
  // 删除会话记录（确认步骤在「⋯」菜单里完成，见 SessionItem）。
  const removeSession = async (id: string) => {
    try {
      await deleteSession(id)
      toast(t('已删除会话记录'))
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), true)
      return
    }
    let remaining: SessionMeta[] = []
    try { remaining = await fetchSessions(); setSessions(remaining) } catch { /* ignore */ }
    if (id !== sidRef.current) return
    // 删掉的是当前会话：切到最新的剩余会话，没有就新建一个。
    try {
      const target = remaining[0]?.ID || (await createSession())
      if (target) await connectSession(target)
    } catch (e) { toast(e instanceof Error ? e.message : String(e), true) }
  }
  // 重命名会话：空标题清空自定义名称，列表回退到派生预览。
  const renameSessionById = async (id: string, title: string) => {
    try {
      const saved = await renameSession(id, title)
      setSessions((prev) => prev.map((s) => (s.ID === id ? { ...s, Title: saved } : s)))
      toast(saved ? t('已重命名会话') : t('已恢复默认名称'))
    } catch (e) { toast(e instanceof Error ? e.message : String(e), true) }
  }
  // 重新生成会话标题：用户 pin 的标题服务端不会覆盖（除非 force）。
  const refreshTitleById = async (id: string) => {
    try {
      const title = await refreshSessionTitle(id)
      if (title) setSessions((prev) => prev.map((s) => (s.ID === id ? { ...s, Title: title } : s)))
      toast(title ? t('已刷新会话标题') : t('标题未变（用户自定义的标题不会被覆盖）'))
    } catch (e) { toast(e instanceof Error ? e.message : String(e), true) }
  }
  const toggleTheme = () => {
    const next = theme === 'dark' ? 'light' : 'dark'
    setTheme(next)
    document.documentElement.dataset.theme = next
    localStorage.setItem('majortom_theme', next)
  }
  const usageBadge = useMemo(() => {
    if (!ready) return null
    const tokens = (ready.prompt_tokens || 0) + (ready.completion_tokens || 0)
    if (tokens <= 0) return null
    return {
      tokens,
      promptTokens: ready.prompt_tokens ?? null,
      completionTokens: ready.completion_tokens ?? null,
      costUsd: ready.cost_usd ?? null,
    }
  }, [ready])

  const showPlan = goal && goal.goal && !['completed', 'cancelled'].includes(goal.status || '')

  return (
    <div className={`agent-page${drawer ? ' drawer-open' : ''}${sidebarCollapsed ? ' sidebar-collapsed' : ''}`}>
      <div className={`sidebar-backdrop${drawer ? ' show' : ''}`} onClick={() => setDrawer(false)} />
      <aside className="agent-sidebar">
        <div className="agent-sidebar-head">
          <button type="button" className="btn btn-solid btn-sm" onClick={newSession}><Plus /> {t('新会话')}</button>
        </div>
	        <div className="agent-sidebar-search">
          <span className="search-icon"><Search /></span>
          <input type="search" placeholder={t('搜索会话…')} value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>
        {search.trim() !== '' && (
          <label className="agent-sidebar-scope">
            <input type="checkbox" checked={searchCurrentWorkspace} onChange={(e) => setSearchCurrentWorkspace(e.target.checked)} />
            {t('仅当前工作目录')}
          </label>
        )}
        <div className="agent-sidebar-list">
          {filteredSessions.length === 0 && (
            <div className="sidebar-empty">
              {searching ? t('搜索中…') : (search.trim() ? t('没有匹配的会话') : t('暂无历史会话'))}
            </div>
          )}
          {filteredSessions.map((s) => (
            <SessionItem
              key={s.ID || ''}
              s={s}
              active={(s.ID || '') === sid}
              hit={searchHitById.get(s.ID || '')}
              onOpen={(id) => { setDrawer(false); void connectSession(id) }}
              onRename={(id, title) => void renameSessionById(id, title)}
              onDelete={(id) => void removeSession(id)}
              onRefreshTitle={(id) => void refreshTitleById(id)}
            />
          ))}
        </div>
      </aside>

      <main className="agent-main">
        <header className="agent-titlebar">
          <button
            type="button"
            className="icon-btn sidebar-toggle"
            title={sidebarToggleLabel}
            aria-label={sidebarToggleLabel}
            aria-expanded={sidebarOpen}
            onClick={toggleSidebar}
          >
            {sidebarOpen ? <PanelLeftClose /> : <PanelLeftOpen />}
          </button>
          <div className="agent-title-copy">
            <h1>{curTitle}</h1>
            <div className="agent-sub">
              {ready ? `${ready.provider} / ${ready.model}${ready.role ? ` · @${ready.role}` : ''} · ${ready.branch || ''} ${ready.cwd || ''}` : t('连接中…')}
            </div>
          </div>
          {(ready?.plan_mode || showPlan) && (
            <span className="chip chip-mint">{t('计划模式')}{goal?.goal ? ` · ${goal.goal.slice(0, 16)}` : ''}</span>
          )}
          <UsageBadge usage={usageBadge} />
          <button
            type="button"
            className="icon-btn insp-toggle"
            title={t('工作区文件 / Trace / 定时任务')}
            aria-label={t('工作区文件 / Trace / 定时任务')}
            aria-pressed={rightPanelOpen}
            onClick={() => {
              if (rightPanelOpen) {
                inspectorLayout.setOpen(false)
                setFilesOpen(false)
                return
              }
              inspectorLayout.setOpen(true)
              setFilesOpen(false)
            }}
          >
            <PanelRight />
          </button>
          <button type="button" className="icon-btn" title={t('设置（⌘/Ctrl + ,）')} aria-label={t('设置')} onClick={() => setSettingsOpen(true)}><Settings /></button>
          <button type="button" className="icon-btn" title={t('切换主题')} aria-label={theme === 'dark' ? t('切换到浅色主题') : t('切换到深色主题')} onClick={toggleTheme}>{theme === 'dark' ? <Sun /> : <Moon />}</button>
        </header>

        <div className={`agent-content ${inspectorLayout.classes}`} ref={inspectorLayout.contentRef}>
          <div className="agent-chat">
            <section
              className="agent-messages"
              ref={messagesRef}
              onScroll={(e) => { const el = e.currentTarget; stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 90 }}
              onClick={(e) => {
                const btn = (e.target as HTMLElement).closest('[data-copy-code]') as HTMLButtonElement | null
                if (!btn) return
                const code = btn.closest('.codeblock')?.querySelector('pre')?.textContent || ''
                void navigator.clipboard?.writeText(code).then(() => toast(t('已复制代码')))
              }}
            >
              {timeline.length === 0 && (
                <div className="agent-empty welcome-a">
                  <pre className="ascii-logo" aria-hidden="true">
                    <span className="row r1">  ▗█▖</span>
                    <span className="row r2"> ▐███▌</span>
                    <span className="row r3">▄▀░█░▀▄</span>
                  </pre>
                  <h2 className="welcome-a-title">Major Tom</h2>
                </div>
              )}
              {nodes.map((node) => {
                if (node.type === 'tools') {
                  return <ToolGroup key={node.key} tools={node.tools} live={node.key === liveToolsKey} />
                }
                const it = node.item
                if (it.kind === 'user') {
                  return (
                    <div className="agent-row agent-row-user" key={it.id}>
                      <span className="agent-row-label">{t('你')}</span>
                      <div className="bubble">
                        {it.content}
                        {it.attachments && it.attachments.length > 0 && (
                          <div className="msg-attachments">
                            {it.attachments.map((a, i) => <img key={i} src={`data:${a.mime_type};base64,${a.data}`} alt={t('附件')} />)}
                          </div>
                        )}
                      </div>
                      <CopyMessageButton text={it.content} />
                    </div>
                  )
                }
                if (it.kind === 'thinking') {
                  return (
                    <details key={it.id} className="thinking-row">
                      <summary>{t('思考过程')}{it.streaming ? ' …' : ''}</summary>
                      <div className="thinking-body">{it.content}</div>
                    </details>
                  )
                }
                if (it.kind === 'assistant') {
                  return (
                    <div className="agent-row agent-row-agent" key={it.id}>
                      <span className="agent-row-label">{t('智能体')}</span>
                      <div className={`bubble${it.streaming ? ' streaming' : ''}`}><Markdown content={it.content} /></div>
                      {!it.streaming && it.content.trim() !== '' && <CopyMessageButton text={it.content} />}
                    </div>
                  )
                }
                return <div key={it.id} className={`notice${it.error ? ' error' : ''}`}>{it.content}</div>
              })}
            </section>

            <section className="agent-pending">
              {showPlan && goal && (
                <div className="plan-card">
                  <div className="plan-head"><Target className="plan-target-icon" /> {t('目标：')}{goal.goal} <span className="chip">{goal.status || 'planning'}</span>
                    {goal.budget_steps ? <span className="chip">{t('预算')} {goal.used_steps || 0}/{goal.budget_steps}</span> : null}
                  </div>
                  {goal.steps && goal.steps.length > 0 && (
                    <div className="plan-steps">
                      {goal.steps.map((st, i) => (
                        <div key={i} className={`plan-step${st.status === 'completed' ? ' done' : st.status === 'blocked' ? ' blocked' : ''}`}>
                          <span className="plan-step-icon"><PlanStepIcon status={st.status} /></span>
                          <span>{st.title}{st.detail ? ` — ${st.detail}` : ''}</span>
                        </div>
                      ))}
                    </div>
                  )}
                  {(goal.status === 'awaiting_approval' || goal.status === 'planning' || goal.status === 'blocked') && (
                    <div className="plan-actions">
                      <button type="button" className="btn btn-sm btn-ghost" onClick={() => handleCommand('/plan cancel')}>{t('取消计划')}</button>
                      <button type="button" className="btn btn-sm btn-solid" onClick={() => handleCommand('/plan approve')}>{t('批准并执行')}</button>
                    </div>
                  )}
                </div>
              )}
              {todo && todo.tasks && todo.tasks.length > 0 && todo.tasks.some((it) => it.state !== 'completed' && it.state !== 'cancelled') && (
                <div className="todo-card">
                  <div className="todo-head">
                    <ListTodo className="todo-head-icon" /> {t('待办')}
                    <span className="chip">{todo.tasks.filter((it) => it.state === 'completed' || it.state === 'cancelled').length}/{todo.tasks.length}</span>
                  </div>
                  <div className="todo-items">
                    {todo.tasks.map((it) => (
                      <div key={it.id} className={`todo-item${it.state === 'completed' ? ' done' : it.state === 'in_progress' ? ' active' : it.state === 'cancelled' ? ' cancelled' : ''}`}>
                        <span className="todo-item-icon"><PlanStepIcon status={it.state === 'cancelled' ? 'blocked' : it.state} /></span>
                        <span>{it.state === 'in_progress' && it.active_form ? it.active_form : it.content}</span>
                      </div>
                    ))}
                  </div>
                </div>
              )}
              <div className="agent-approvals">
                {approvals.map((a) => <ApprovalCard key={a.request_id} approval={a} onRespond={respondApproval} />)}
              </div>
              <div className="agent-approvals">
                {questions.map((q) => <QuestionCard key={q.request_id} question={q} onSubmit={respondQuestion} />)}
              </div>
            </section>

            <Composer
              disabled={!sid}
              streaming={streaming}
              ready={ready}
              queue={queue}
              onSend={handleSend}
              onStop={stop}
              onCommand={handleCommand}
              onRemoveQueued={(id) => { queueRef.current = queueRef.current.filter((q) => q.id !== id); setQueue(queueRef.current) }}
              onSetMode={(mode) => {
                const ws = wsRef.current
                if (!ws || ws.readyState !== WebSocket.OPEN) { toast(t('连接未就绪，无法切换审批模式'), true); return }
                ws.send(JSON.stringify({ type: 'set_mode', mode }))
              }}
              onSetPreset={(preset, confirm) => {
                const ws = wsRef.current
                if (!ws || ws.readyState !== WebSocket.OPEN) { toast(t('连接未就绪，无法切换权限预设'), true); return }
                ws.send(JSON.stringify({ type: 'set_permission_preset', preset, confirm: !!confirm }))
              }}
              onOpenRoles={() => { setSettingsSection('roles'); setSettingsOpen(true) }}
              onOpenModels={() => { setSettingsSection('llm'); setSettingsOpen(true) }}
            />
          </div>
          {rightPanelOpen && (
            <>
              {resizerEnabled(inspectorLayout.layoutMode) && (
                <InspectorResizer
                  size={inspectorLayout.size}
                  contentWidth={inspectorLayout.contentWidth}
                  contentHeight={inspectorLayout.contentHeight}
                  onResize={inspectorLayout.setSize}
                  onReset={inspectorLayout.resetSize}
                  targetRef={inspectorLayout.contentRef}
                />
              )}
              <InspectorPanel
                sessionId={sid}
                model={inspector.model}
                state={inspector.state}
                layout={inspectorLayout.layoutMode}
                onClose={() => {
                  inspectorLayout.setOpen(false)
                  setFilesOpen(false)
                }}
                onRetry={() => void inspector.refresh()}
                turns={inspector.turns}
                selectedTurnId={inspector.selectedTurnId}
                onSelectTurn={inspector.selectTurn}
                tab={rightTab}
                onTabChange={setRightTab}
              />
            </>
          )}
        </div>
      </main>

      <SettingsModal
        open={settingsOpen}
        section={settingsSection}
        onClose={() => setSettingsOpen(false)}
        onCommand={(text) => { void handleCommand(text) }}
        onSaved={(snap) => { setLang(snap.settings.language); setLangTick((n) => n + 1) }}
      />

      <div className="toasts">
        {toasts.map((t) => <div key={t.id} className={`toast${t.error ? ' error' : ''}`}>{t.text}</div>)}
      </div>
    </div>
  )
}