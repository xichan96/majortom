import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { createSession, fetchHistory, fetchSessions } from './api'
import { ApprovalCard } from './components/ApprovalCard'
import { Composer } from './components/Composer'
import { Markdown } from './components/Markdown'
import { QuestionCard } from './components/QuestionCard'
import { ToolCard } from './components/ToolCard'
import type {
  AgentTask, ApprovalReq, Attachment, GoalState, Item, QueueItem, QuestionReq, RawMsg, Ready, SessionMeta,
} from './types'

let seq = 0
const uid = () => `m${Date.now()}_${++seq}`

// isSteerableChat mirrors the server rule: plain chat can be injected into a
// running turn; "!", "/" commands and "@role" need a turn boundary.
const isSteerableChat = (text: string) => {
  if (text.startsWith('@') || text.startsWith('!')) return false
  return !text.startsWith('/') || text.startsWith('/dev')
}

function formatTime(s?: string): string {
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s.slice(0, 10)
  return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

function mapHistory(raw: RawMsg[]): Item[] {
  const out: Item[] = []
  const toolIndex = new Map<string, number>()
  for (const m of raw) {
    const role = m.Role || m.role || ''
    const content = m.Content ?? m.content ?? ''
    if (role === 'user') {
      out.push({ kind: 'user', id: uid(), content, attachments: m.Attachments })
    } else if (role === 'assistant') {
      if (content) out.push({ kind: 'assistant', id: uid(), content })
      for (const tc of m.ToolCalls || []) {
        const id = tc.ID || uid()
        const args = typeof tc.Arguments === 'string' ? tc.Arguments : JSON.stringify(tc.Arguments || {})
        toolIndex.set(id, out.length)
        out.push({ kind: 'tool', id, name: tc.Name || 'tool', summary: args, status: 'completed' })
      }
    } else if (role === 'tool') {
      const id = m.ToolCallID || ''
      const idx = toolIndex.get(id)
      if (idx !== undefined && out[idx]?.kind === 'tool') {
        out[idx] = { kind: 'tool', id, name: m.ToolName || (out[idx] as { name?: string }).name || 'tool', summary: (out[idx] as { summary?: string }).summary, content, status: m.IsError ? 'failed' : 'completed' }
      } else {
        out.push({ kind: 'tool', id: id || uid(), name: m.ToolName || 'tool', summary: '', content, status: m.IsError ? 'failed' : 'completed' })
      }
    }
  }
  return out
}

const STARTERS = [
  '检查当前仓库结构并总结关键模块',
  '/init',
  '/skills',
  '/roles',
  '/config',
  '查看当前磁盘和进程状态',
]

export default function App() {
  const [sessions, setSessions] = useState<SessionMeta[]>([])
  const [search, setSearch] = useState('')
  const [sid, setSid] = useState('')
  const [drawer, setDrawer] = useState(false)
  const [theme, setTheme] = useState<'light' | 'dark'>(() => (document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light'))
  const [conn, setConn] = useState<'connecting' | 'open' | 'reconnecting'>('connecting')
  const [ready, setReady] = useState<Ready | null>(null)
  const [timeline, setTimeline] = useState<Item[]>([])
  const [streaming, setStreaming] = useState(false)
  const [approvals, setApprovals] = useState<ApprovalReq[]>([])
  const [questions, setQuestions] = useState<QuestionReq[]>([])
  const [goal, setGoal] = useState<GoalState | null>(null)
  const [queue, setQueue] = useState<QueueItem[]>([])
  const [agents, setAgents] = useState<AgentTask[]>([])
  const [agentsOpen, setAgentsOpen] = useState(false)
  const [toasts, setToasts] = useState<{ id: number; text: string; error?: boolean }[]>([])

  const wsRef = useRef<WebSocket | null>(null)
  const sidRef = useRef('')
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

  const toast = useCallback((text: string, error = false) => {
    const id = ++toastSeq.current
    setToasts((prev) => [...prev, { id, text, error }])
    window.setTimeout(() => setToasts((prev) => prev.filter((t) => t.id !== id)), 3200)
  }, [])

  const setStreamingBoth = (v: boolean) => { streamingRef.current = v; setStreaming(v) }

  const refreshSessions = useCallback(async () => {
    try { setSessions(await fetchSessions()) } catch { /* ignore */ }
  }, [])

  const transmit = useCallback((text: string, attachments: Attachment[]) => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) { toast('连接未就绪，无法发送', true); return }
    setTimeline((prev) => [...prev, { kind: 'user', id: uid(), content: text, attachments: attachments.length ? attachments : undefined }])
    setStreamingBoth(true)
    if (text.startsWith('!')) {
      ws.send(JSON.stringify({ type: 'shell', text: text.slice(1).trim(), in_context: true }))
    } else if (text.startsWith('/')) {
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
      setStreamingBoth(false)
      setTimeline((prev) => prev.map((it) => (it.kind === 'assistant' && it.streaming ? { ...it, streaming: false } : it)))
      void refreshSessions()
    } else if (type === 'event') {
      const kind = String(m.kind || '')
      const content = String(m.content || '')
      if (kind === 'assistant_delta') {
        setTimeline((prev) => {
          const last = prev[prev.length - 1]
          if (last && last.kind === 'assistant' && last.streaming) {
            return [...prev.slice(0, -1), { ...last, content: last.content + content }]
          }
          return [...prev, { kind: 'assistant', id: uid(), content, streaming: true }]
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
        setTimeline((prev) => [...prev, { kind: 'tool', id: String(m.tool_call_id || uid()), name: String(m.tool_name || 'tool'), summary: String(m.summary || ''), status: 'running' }])
      } else if (kind === 'tool_result') {
        const id = String(m.tool_call_id || '')
        const isErr = Boolean(m.is_error)
        setTimeline((prev) => {
          let found = false
          const next = prev.map((it) => {
            if (it.kind === 'tool' && it.id === id) {
              found = true
              return { ...it, name: String(m.tool_name || it.name), summary: String(m.summary || it.summary || ''), content, status: isErr ? 'failed' : 'completed' } as Item
            }
            return it
          })
          if (found) return next
          return [...prev, { kind: 'tool', id: id || uid(), name: String(m.tool_name || 'tool'), summary: String(m.summary || ''), content, status: isErr ? 'failed' : 'completed' }]
        })
      } else if (kind === 'plan') {
        if (m.goal) setGoal(m.goal as GoalState)
      } else if (kind === 'cleared') {
        setTimeline([])
        setGoal(null)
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
      setTimeline((prev) => prev.map((it) => (it.kind === 'assistant' && it.streaming ? { ...it, streaming: false } : it)))
      void refreshSessions()
      drainQueue()
    } else if (type === 'approval_request') {
      setApprovals((prev) => [...prev, m as unknown as ApprovalReq])
    } else if (type === 'question_request') {
      setQuestions((prev) => [...prev, m as unknown as QuestionReq])
    } else if (type === 'agents') {
      setAgents((m.tasks as AgentTask[]) || [])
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
      if (sidRef.current === id) setTimeline(mapHistory(messages))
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
    const title = sessions.find((s) => s.ID === sid)?.Preview || (sid ? `会话 ${sid}` : '新会话')
    document.title = `majortom · ${title}`
  }, [sessions, sid])

  const filteredSessions = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return sessions
    return sessions.filter((s) => `${s.ID} ${s.Preview}`.toLowerCase().includes(q))
  }, [sessions, search])

  const curTitle = sessions.find((s) => s.ID === sid)?.Preview || (sid ? `会话 ${sid}` : '新会话')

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
  const toggleTheme = () => {
    const next = theme === 'dark' ? 'light' : 'dark'
    setTheme(next)
    document.documentElement.dataset.theme = next
    localStorage.setItem('majortom_theme', next)
  }
  const openAgents = () => {
    const next = !agentsOpen
    setAgentsOpen(next)
    if (next) wsRef.current?.send(JSON.stringify({ type: 'agents_list' }))
  }
  const cancelAgent = (taskId: string) => { wsRef.current?.send(JSON.stringify({ type: 'agents_cancel', task_id: taskId })) }

  const usageText = useMemo(() => {
    if (!ready) return ''
    const parts: string[] = []
    if (ready.context_window) parts.push(`ctx ${Math.round(((ready.context_tokens || 0) / ready.context_window) * 100)}%`)
    const total = (ready.prompt_tokens || 0) + (ready.completion_tokens || 0)
    if (total) parts.push(`${total} tok`)
    if (ready.cost_usd && ready.cost_usd > 0) parts.push(`$${ready.cost_usd.toFixed(4)}`)
    return parts.join(' · ')
  }, [ready])

  const runningAgents = ready?.agents_running || agents.filter((a) => a.status === 'running').length
  const showPlan = goal && goal.goal && !['completed', 'cancelled'].includes(goal.status || '')

  return (
    <div className={`agent-page${drawer ? ' drawer-open' : ''}`}>
      <div className={`sidebar-backdrop${drawer ? ' show' : ''}`} onClick={() => setDrawer(false)} />
      <aside className="agent-sidebar">
        <div className="agent-sidebar-head">
          <span className="agent-sidebar-title">智能体会话</span>
          <button type="button" className="btn btn-solid btn-sm" onClick={newSession}>＋ 新会话</button>
        </div>
        <div className="agent-sidebar-search">
          <span className="search-icon">⌕</span>
          <input type="search" placeholder="搜索会话…" value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>
        <div className="agent-sidebar-list">
          {filteredSessions.length === 0 && <div className="sidebar-empty">暂无历史会话</div>}
          {filteredSessions.map((s) => {
            const id = s.ID || ''
            return (
              <button type="button" key={id} className={`session-item${id === sid ? ' active' : ''}`} onClick={() => { setDrawer(false); void connectSession(id) }}>
                <span className="s-preview">{s.Preview || '（无预览）'}</span>
                <span className="s-meta"><span>{formatTime(s.Updated)}</span><span>{s.Turns || 0} 轮</span></span>
              </button>
            )
          })}
        </div>
      </aside>

      <main className="agent-main">
        <header className="agent-titlebar">
          <button type="button" className="icon-btn mobile-only" aria-label="会话列表" onClick={() => setDrawer((v) => !v)}>☰</button>
          <div className="agent-title-copy">
            <div className="eyebrow"><span className="logo-dot" /> majortom 智能体</div>
            <h1>{curTitle}</h1>
            <div className="agent-sub">
              {ready ? `${ready.provider} / ${ready.model} · @${ready.role} · ${ready.branch || ''} ${ready.cwd || ''}` : '连接中…'}
            </div>
          </div>
          <span className={`conn-chip ${conn}`}><i className="dot" /><span>{conn === 'open' ? '已连接' : conn === 'reconnecting' ? '重连中…' : '连接中…'}</span></span>
          {(ready?.plan_mode || showPlan) && (
            <span className="chip chip-mint">计划模式{goal?.goal ? ` · ${goal.goal.slice(0, 16)}` : ''}</span>
          )}
          {usageText && <span className="chip chip-usage" title={ready?.usage || ''}>{usageText}</span>}
          <button type="button" className="icon-btn" title="子代理任务" onClick={openAgents}>
            ◈{runningAgents > 0 && <span className="badge">{runningAgents}</span>}
          </button>
          <button type="button" className="icon-btn" title="切换主题" onClick={toggleTheme}>{theme === 'dark' ? '☀' : '☾'}</button>
        </header>

        <section
          className="agent-messages"
          ref={messagesRef}
          onScroll={(e) => { const el = e.currentTarget; stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 90 }}
          onClick={(e) => {
            const btn = (e.target as HTMLElement).closest('[data-copy-code]') as HTMLButtonElement | null
            if (!btn) return
            const code = btn.closest('.codeblock')?.querySelector('pre')?.textContent || ''
            void navigator.clipboard?.writeText(code).then(() => toast('已复制代码'))
          }}
        >
          {timeline.length === 0 && (
            <div className="agent-empty">
              <strong>欢迎使用 majortom 智能体</strong>
              <p>输入任务开始对话；支持 / 斜杠命令与技能、@ 角色切换、! 直接执行本地 shell，以及图片附件。</p>
              <div className="starters">
                {STARTERS.map((s) => (
                  <button type="button" key={s} className="starter" onClick={() => handleSend(s, [])}>{s}</button>
                ))}
              </div>
            </div>
          )}
          {timeline.map((it) => {
            if (it.kind === 'user') {
              return (
                <div className="agent-row agent-row-user" key={it.id}>
                  <span className="agent-row-label">你</span>
                  <div className="bubble">
                    {it.content}
                    {it.attachments && it.attachments.length > 0 && (
                      <div className="msg-attachments">
                        {it.attachments.map((a, i) => <img key={i} src={`data:${a.mime_type};base64,${a.data}`} alt="附件" />)}
                      </div>
                    )}
                  </div>
                </div>
              )
            }
            if (it.kind === 'assistant') {
              return (
                <div className="agent-row agent-row-agent" key={it.id}>
                  <span className="agent-row-label">智能体</span>
                  <div className={`bubble${it.streaming ? ' streaming' : ''}`}><Markdown content={it.content} /></div>
                </div>
              )
            }
            if (it.kind === 'tool') {
              return <ToolCard key={it.id} name={it.name} summary={it.summary} content={it.content} status={it.status} />
            }
            return <div key={it.id} className={`notice${it.error ? ' error' : ''}`}>{it.content}</div>
          })}
        </section>

        <section className="agent-pending">
          {showPlan && goal && (
            <div className="plan-card">
              <div className="plan-head">◆ 目标：{goal.goal} <span className="chip">{goal.status || 'planning'}</span>
                {goal.budget_steps ? <span className="chip">预算 {goal.used_steps || 0}/{goal.budget_steps}</span> : null}
              </div>
              {goal.steps && goal.steps.length > 0 && (
                <div className="plan-steps">
                  {goal.steps.map((st, i) => (
                    <div key={i} className={`plan-step${st.status === 'completed' ? ' done' : st.status === 'blocked' ? ' blocked' : ''}`}>
                      <span>{st.status === 'completed' ? '✓' : st.status === 'in_progress' ? '↻' : st.status === 'blocked' ? '!' : '○'}</span>
                      <span>{st.title}{st.detail ? ` — ${st.detail}` : ''}</span>
                    </div>
                  ))}
                </div>
              )}
              {(goal.status === 'awaiting_approval' || goal.status === 'planning' || goal.status === 'blocked') && (
                <div className="plan-actions">
                  <button type="button" className="btn btn-sm btn-ghost" onClick={() => handleCommand('/plan cancel')}>取消计划</button>
                  <button type="button" className="btn btn-sm btn-solid" onClick={() => handleCommand('/plan approve')}>批准并执行</button>
                </div>
              )}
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
        />
      </main>

      <aside className={`agents-panel${agentsOpen ? ' open' : ''}`}>
        <div className="agents-panel-head">
          <strong>子代理任务</strong>
          <span className="spacer" />
          <button type="button" className="icon-btn sm" title="刷新" onClick={() => wsRef.current?.send(JSON.stringify({ type: 'agents_list' }))}>↻</button>
          <button type="button" className="icon-btn sm" title="关闭" onClick={() => setAgentsOpen(false)}>×</button>
        </div>
        <div className="agents-panel-body">
          {agents.length === 0 && <div className="agents-empty">暂无子代理任务</div>}
          {agents.map((t) => (
            <div className="agent-task" key={t.task_id}>
              <div className="agent-task-head">
                <span className={`agent-tool-state ${t.status === 'running' ? 'running' : t.status === 'completed' ? 'completed' : 'failed'}`}>
                  <i className="dot" />{t.status || 'unknown'}
                </span>
                <span className="agent-task-name">{t.task_name || t.task_id}</span>
                <span className="spacer" />
                {t.status === 'running' && <button type="button" className="btn btn-sm btn-ghost" onClick={() => cancelAgent(t.task_id)}>取消</button>}
              </div>
              <div className="agent-task-meta">@{t.agent || 'general'}{t.duration_ms ? ` · ${Math.round(t.duration_ms / 1000)}s` : ''}{t.progress ? ` · ${t.progress}` : ''}</div>
              {(t.worktree_branch || t.diff_stat) && <div className="agent-task-meta">{t.worktree_branch} {t.diff_stat}</div>}
              {(t.output || t.error) && <pre className="agent-task-body">{t.error || t.output}</pre>}
            </div>
          ))}
        </div>
      </aside>

      <div className="toasts">
        {toasts.map((t) => <div key={t.id} className={`toast${t.error ? ' error' : ''}`}>{t.text}</div>)}
      </div>
    </div>
  )
}
