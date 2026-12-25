/**
 * Inspector 数据流 hook（§5.3）。
 *
 * 维护：`epoch` / `lastSeq` / `needsRefresh` / 当前回合元数据 / spans / openSpans /
 * live provisional 行 / loading / error / captureEnabled / available。
 *
 * 连接与重连（每次 WS `ready`）：
 * 1. 调用方发送 `subscribe_trace`；
 * 2. 收到 `trace_subscribed`：设置新 epoch、`lastSeq=0`，用 `active_turn` + `open_spans`
 *    恢复进行中的行，然后强制一次 HTTP `fetchSessionTraces` 补齐持久数据；
 * 3. 实时 `trace` / `turn_started` 合并；同 epoch 下 seq 缺口或新 epoch 立即置
 *    `needsRefresh` 并触发一次防抖 HTTP 刷新（去重合并，不覆盖 timeline）。
 *
 * `done` 到达时不立刻取消 running 行：等待对应 turn end summary（trace 通道）；
 * 500ms 内未收到或检测到 seq 缺口则触发一次 HTTP 刷新，刷新后仍无 summary 才把
 * running 行标为 cancelled / 未完成。WS 断开时立即标未完成。
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { fetchHistory, fetchSessionTraces } from '../api'
import { mapHistory } from '../history'
import type { Item, ToolItem } from '../types'
import {
  buildInspectorModel,
  mergeActiveTurn,
  mergeHistoryTrace,
  mergeLiveRows,
  mergeOpenSpans,
  mergeSpans,
  mergeTraceMessage,
  toolIndexKey,
  turnTraceToMeta,
} from './model'
import type { ToolIndex, ToolIndexEntry } from './model'
import type {
  ActiveTurn,
  InspectorModel,
  InspectorSpan,
  InspectorState,
  LiveRow,
  SessionTrace,
  TraceMessage,
  TraceSubscribed,
  TurnMeta,
  TurnTrace,
} from './types'

/** `done` 之后等待 turn end summary 的有界超时（ms）。 */
export const DONE_SUMMARY_TIMEOUT_MS = 500
/** seq 缺口 / 新 epoch 触发的 HTTP 刷新防抖（ms）。 */
export const REFRESH_DEBOUNCE_MS = 60

const EMPTY_STATE: InspectorState = {
  epoch: '',
  lastSeq: 0,
  needsRefresh: false,
  turnId: '',
  turnMeta: null,
  spans: [],
  openSpans: [],
  live: [],
  loading: false,
  error: null,
  captureEnabled: true,
  available: true,
  scanTruncated: false,
}

/** 从一条会话历史里抽出工具索引（只收带 turnId 的条目，禁止只按 call_id）。 */
export function toolIndexFromItems(items: Item[], into?: ToolIndex): ToolIndex {
  const index: ToolIndex = into ?? new Map<string, ToolIndexEntry>()
  for (const it of items) {
    if (it.kind !== 'tool') continue
    const tool = it as ToolItem
    if (!tool.turnId) continue
    index.set(toolIndexKey(tool.turnId, tool.id), {
      name: tool.name,
      args: tool.args,
      content: tool.content,
      summary: tool.summary,
      status: tool.status,
      startedAt: tool.startedAt,
      endedAt: tool.endedAt,
    })
  }
  return index
}

/** phase=start 的 span → provisional running 行（end 阶段由权威 span 接管）。 */
function liveFromTraceMessage(msg: TraceMessage): LiveRow | null {
  const span = msg.span
  if (!span) return null
  if (msg.phase !== 'start' && span.status !== 'running') return null
  const turnId = msg.turn_id || span.turn_id
  if (!turnId) return null
  if (span.kind === 'llm') {
    const iteration =
      typeof span.attrs?.iteration === 'number' ? span.attrs.iteration : undefined
    return {
      turnId,
      kind: 'llm',
      iteration,
      tsUs: span.ts_us,
      durUs: span.dur_us,
      status: 'running',
      provisional: true,
    }
  }
  if (span.kind === 'tool' || span.kind === 'mcp') {
    return {
      turnId,
      kind: span.kind,
      key: span.call_id,
      name: span.name,
      tsUs: span.ts_us,
      durUs: span.dur_us,
      status: 'running',
      provisional: true,
    }
  }
  if (span.kind === 'approval') {
    return {
      turnId,
      kind: 'approval',
      key: span.call_id || String(span.ts_us),
      name: span.name,
      tsUs: span.ts_us,
      durUs: span.dur_us,
      status: 'running',
      provisional: true,
    }
  }
  return null
}

/** open_spans 快照 → provisional live 行（重连后 HTTP 刷新会清掉 running 状态，快照要留住）。 */
function liveRowsFromOpenSpans(spans: InspectorSpan[]): LiveRow[] {
  return spans
    .map((s) => liveFromTraceMessage({ type: 'trace', phase: 'start', span: s, turn_id: s.turn_id }))
    .filter((r): r is LiveRow => r !== null)
}

/** 把某回合仍为 running 的行标为 cancelled（纯函数，供 applyTrace / markTurnUnfinished 复用）。 */
function markUnfinished(state: InspectorState, turnId: string): InspectorState {
  const meta = state.turnMeta && state.turnMeta.turnId === turnId ? state.turnMeta : null
  return {
    ...state,
    turnMeta: meta ? { ...meta, ongoing: false } : meta,
    spans: state.spans.map((s) =>
      (!s.turn_id || s.turn_id === turnId) && s.status === 'running'
        ? { ...s, status: 'cancelled' }
        : s,
    ),
    live: state.live.map((r) =>
      r.turnId === turnId && (r.status === 'running' || r.status === undefined)
        ? { ...r, status: 'cancelled' }
        : r,
    ),
    openSpans: state.openSpans.filter((s) => s.turn_id && s.turn_id !== turnId),
  }
}

export interface UseInspectorOptions {
  /** 当前会话 id；空则不加载。 */
  sessionId: string
  /** 工具索引（由 App 维护，按 `${turnId}:${callId}` 建 Map）。 */
  toolIndex: ToolIndex
  /** 是否已打开 Inspector：关闭时不发请求。 */
  enabled?: boolean
  /** 外部注入的「当前时间」（测试用）。 */
  now?: () => number
}

export interface UseInspectorResult {
  model: InspectorModel
  state: InspectorState
  /** 手动刷新（重试按钮）。 */
  refresh: () => Promise<void>
  /** WS `trace_subscribed` 响应。 */
  handleTraceSubscribed: (msg: TraceSubscribed) => void
  /** WS `trace` / `turn_started` 消息。 */
  handleTraceMessage: (msg: TraceMessage) => void
  /** WS `done`（带 turn_id）。 */
  handleDone: (turnId?: string) => void
  /** WS 断开：立即把 running 行标为未完成。 */
  handleSocketClosed: () => void
  /** 会话切换：清空全部状态。 */
  reset: () => void
  /** 实时 provisional 行（tool_call / tool_result / approval_request / question_request）。 */
  pushLive: (row: LiveRow) => void
  /** 用会话历史刷新工具索引（含 turn_id 关联）。 */
  refreshToolIndex: () => Promise<ToolIndex>
  /** 回合列表（最新在前，包含进行中的实时回合）。 */
  turns: TurnMeta[]
  /** 当前展示的回合 id（仅用于兼容旧调用；列表默认展示所有回合）。 */
  selectedTurnId: string
  /** 切换查看的回合（仅用于兼容旧调用）。 */
  selectTurn: (turnId: string) => void
}

export function useInspector(options: UseInspectorOptions): UseInspectorResult {
  const { sessionId, toolIndex, enabled = true, now = Date.now } = options
  const [state, setState] = useState<InspectorState>(EMPTY_STATE)
  const [historyTurns, setHistoryTurns] = useState<TurnTrace[]>([])
  const [selectedTurnId, setSelectedTurnId] = useState('')

  const stateRef = useRef(state)
  stateRef.current = state
  const sessionRef = useRef(sessionId)
  sessionRef.current = sessionId
  const nowRef = useRef(now)
  nowRef.current = now

  const refreshTimerRef = useRef<number | null>(null)
  const doneTimerRef = useRef<number | null>(null)
  const doneTurnRef = useRef<string | null>(null)
  const openSnapshotRef = useRef<InspectorSpan[]>([])
  /** 已收到 done、等待 turn end summary 结算的回合（跨刷新保留，直到 summary / 超时兜底完成）。 */
  const settledTurnRef = useRef<string | null>(null)
  const inFlightRef = useRef(false)
  const mountedRef = useRef(true)
  const prevLiveTurnRef = useRef('')

  useEffect(
    () => () => {
      mountedRef.current = false
      if (refreshTimerRef.current !== null) window.clearTimeout(refreshTimerRef.current)
      if (doneTimerRef.current !== null) window.clearTimeout(doneTimerRef.current)
    },
    [],
  )

  const clearDoneTimer = useCallback(() => {
    if (doneTimerRef.current !== null) {
      window.clearTimeout(doneTimerRef.current)
      doneTimerRef.current = null
    }
  }, [])

  /** 把指定回合仍为 running 的行标为 cancelled（未完成）。 */
  const markTurnUnfinished = useCallback((turnId?: string) => {
    setState((prev) => {
      const target = turnId || prev.turnId
      if (!target) return prev
      const meta = prev.turnMeta && prev.turnMeta.turnId === target ? prev.turnMeta : null
      const nextMeta = meta ? { ...meta, ongoing: false } : meta
      const nextSpans = prev.spans.map((s) =>
        (!s.turn_id || s.turn_id === target) && s.status === 'running'
          ? { ...s, status: 'cancelled' }
          : s,
      )
      const nextLive = prev.live.map((r) =>
        r.turnId === target && (r.status === 'running' || r.status === undefined)
          ? { ...r, status: 'cancelled' }
          : r,
      )
      // 连接断开 / 回合结束：open 表不再可信，清掉进行中的快照
      const nextOpen = prev.openSpans.filter((s) => s.turn_id && s.turn_id !== target)
      return { ...prev, turnMeta: nextMeta, spans: nextSpans, live: nextLive, openSpans: nextOpen }
    })
  }, [])

  /**
   * 纯函数：把 HTTP 拉回来的 trace 合并进状态。
   * 刷新后仍没有 turn end summary 时，把 done 回合的 running 行标为未完成。
   */
  const applyTrace = useCallback(
    (prev: InspectorState, trace: SessionTrace): InspectorState => {
      let merged = mergeHistoryTrace(prev, trace.turns, {
        captureEnabled: trace.capture_enabled,
        available: trace.available,
        scanTruncated: Boolean(trace.scan_truncated),
      })
      // 重连快照里的 open_spans 在 HTTP 刷新后仍要保留（文件里只有已结束的 span）
      if (openSnapshotRef.current.length > 0) {
        merged = {
          ...merged,
          openSpans: mergeOpenSpans(merged.openSpans, openSnapshotRef.current),
          live: mergeLiveRows(merged.live, liveRowsFromOpenSpans(openSnapshotRef.current)),
        }
      }
      const pending = doneTurnRef.current || settledTurnRef.current
      if (pending && merged.turnMeta && merged.turnMeta.turnId === pending && !merged.turnMeta.complete) {
        // done 已到且刷新后仍无 turn end summary：该回合按未完成结算
        return { ...markUnfinished(merged, pending), needsRefresh: false }
      }
      return { ...merged, needsRefresh: false }
    },
    [],
  )

  /** HTTP 拉取持久 trace（去重合并，不覆盖 timeline / 选中态）。 */
  const loadTraces = useCallback(async () => {
    const id = sessionRef.current
    if (!id || inFlightRef.current) return
    inFlightRef.current = true
    setState((prev) => ({ ...prev, loading: true, error: null }))
    try {
      const trace = await fetchSessionTraces(id)
      if (!mountedRef.current || sessionRef.current !== id) return
      setHistoryTurns(Array.isArray(trace.turns) ? trace.turns : [])
      setState((prev) => ({ ...applyTrace(prev, trace), loading: false }))
      // 刷新落地后 done 等待结束：清掉计时器与待结算回合
      clearDoneTimer()
      doneTurnRef.current = null
    } catch (e) {
      if (!mountedRef.current || sessionRef.current !== id) return
      setState((prev) => ({
        ...prev,
        loading: false,
        error: e instanceof Error ? e.message : String(e),
      }))
    } finally {
      inFlightRef.current = false
    }
  }, [applyTrace, clearDoneTimer])

  /** 防抖刷新：seq 缺口 / 新 epoch / done 超时共用一条通路。 */
  const scheduleRefresh = useCallback(
    (delay = REFRESH_DEBOUNCE_MS) => {
      if (refreshTimerRef.current !== null) return
      refreshTimerRef.current = window.setTimeout(() => {
        refreshTimerRef.current = null
        void loadTraces()
      }, delay)
    },
    [loadTraces],
  )

  const refreshToolIndex = useCallback(async (): Promise<ToolIndex> => {
    const id = sessionRef.current
    if (!id) return toolIndex
    try {
      const { messages } = await fetchHistory(id)
      if (!mountedRef.current || sessionRef.current !== id) return toolIndex
      return toolIndexFromItems(mapHistory(messages))
    } catch {
      return toolIndex
    }
  }, [toolIndex])

  const refresh = useCallback(async () => {
    await loadTraces()
  }, [loadTraces])

  const reset = useCallback(() => {
    clearDoneTimer()
    doneTurnRef.current = null
    settledTurnRef.current = null
    openSnapshotRef.current = []
    prevLiveTurnRef.current = ''
    setHistoryTurns([])
    setSelectedTurnId('')
    if (refreshTimerRef.current !== null) {
      window.clearTimeout(refreshTimerRef.current)
      refreshTimerRef.current = null
    }
    setState(EMPTY_STATE)
  }, [clearDoneTimer])

  // 会话切换：清空状态并拉一次历史 trace
  useEffect(() => {
    reset()
    if (!sessionId || !enabled) return
    void loadTraces()
  }, [sessionId, enabled, reset, loadTraces])

  const handleTraceSubscribed = useCallback(
    (msg: TraceSubscribed) => {
      // open_spans 快照：恢复进行中的行（重连后 HTTP 刷新会清掉 running 状态，快照要留住）
      const openSnapshot = (msg.open_spans || []).map((s) => ({
        ...s,
        turn_id: s.turn_id || msg.active_turn?.turn_id,
        status: s.status || 'running',
      }))
      openSnapshotRef.current = openSnapshot
      doneTurnRef.current = null
      settledTurnRef.current = null
      setState((prev) => {
        let next: InspectorState = {
          ...prev,
          epoch: msg.epoch || prev.epoch,
          lastSeq: 0,
          needsRefresh: true,
        }
        // active_turn 快照：合并而不覆盖已有回合数据
        if (msg.active_turn) {
          const meta = mergeActiveTurn(next.turnMeta, msg.active_turn as ActiveTurn)
          if (meta) {
            next = { ...next, turnMeta: meta, turnId: meta.turnId }
          }
        }
        if (openSnapshot.length > 0) {
          next = { ...next, openSpans: mergeOpenSpans(next.openSpans, openSnapshot) }
          const live = openSnapshot
            .map((s) =>
              liveFromTraceMessage({ type: 'trace', phase: 'start', span: s, turn_id: s.turn_id }),
            )
            .filter((r): r is LiveRow => r !== null)
          next = { ...next, live: mergeLiveRows(next.live, live) }
        }
        return next
      })
      // 新订阅强制刷新持久数据
      scheduleRefresh(0)
    },
    [scheduleRefresh],
  )

  const handleTraceMessage = useCallback(
    (msg: TraceMessage) => {
      const result = mergeTraceMessage(stateRef.current, msg, nowRef.current())
      const merged = result.state
      // 实时行：start 阶段补 provisional 行；end 阶段用权威 span 替换
      let live = merged.live
      if (msg.span && msg.phase === 'start') {
        const row = liveFromTraceMessage(msg)
        if (row) live = mergeLiveRows(live, [row])
      }
      if (msg.span && msg.phase === 'end') {
        const key = msg.span.turn_id || msg.turn_id
        live = live.filter((r) => {
          if (r.kind === 'llm' && msg.span?.kind === 'llm') {
            const iteration =
              typeof msg.span.attrs?.iteration === 'number' ? msg.span.attrs.iteration : undefined
            return !(r.turnId === key && r.iteration === iteration)
          }
          if (msg.span?.kind === 'tool' || msg.span?.kind === 'mcp') {
            return !(r.turnId === key && r.kind === msg.span.kind && r.key === msg.span.call_id)
          }
          if (msg.span?.kind === 'approval') {
            const callId = msg.span.call_id
            return !(
              r.turnId === key &&
              r.kind === 'approval' &&
              (callId ? r.key === callId : true)
            )
          }
          return true
        })
      }
      // 进行中的 span（open 表）补 provisional 行，重连快照恢复后也能看到 running
      for (const open of merged.openSpans) {
        const row = liveFromTraceMessage({ type: 'trace', phase: 'start', span: open, turn_id: open.turn_id })
        if (row) live = mergeLiveRows(live, [row])
      }
      const next: InspectorState = { ...merged, live }
      stateRef.current = next
      setState(next)
      if (result.gap || result.newEpoch) scheduleRefresh()
      if (result.summary) {
        clearDoneTimer()
        doneTurnRef.current = null
        settledTurnRef.current = null
      }
    },
    [scheduleRefresh, clearDoneTimer],
  )

  const handleDone = useCallback(
    (turnId?: string) => {
      // 不立刻取消 running 行：等待 turn end summary（有界超时 + seq 缺口兜底）
      clearDoneTimer()
      const target = turnId || stateRef.current.turnId
      doneTurnRef.current = target || null
      settledTurnRef.current = target || null
      const meta = stateRef.current.turnMeta
      if (meta && meta.complete && (!target || meta.turnId === target)) return
      doneTimerRef.current = window.setTimeout(() => {
        doneTimerRef.current = null
        void loadTraces()
      }, DONE_SUMMARY_TIMEOUT_MS)
    },
    [clearDoneTimer, loadTraces],
  )

  const handleSocketClosed = useCallback(() => {
    clearDoneTimer()
    markTurnUnfinished()
  }, [clearDoneTimer, markTurnUnfinished])

  const pushLive = useCallback((row: LiveRow) => {
    setState((prev) => ({ ...prev, live: mergeLiveRows(prev.live, [row]) }))
  }, [])

  const liveTurnId = state.turnMeta?.turnId ?? ''

  // 新的实时回合开始时，如果用户没有手动固定查看某个历史回合，则自动切到新回合
  useEffect(() => {
    const prev = prevLiveTurnRef.current
    prevLiveTurnRef.current = liveTurnId
    if (liveTurnId && liveTurnId !== prev) {
      setSelectedTurnId((selected) => (!selected || selected === prev ? liveTurnId : selected))
    }
  }, [liveTurnId])

  // 可切换回合列表：HTTP 历史 + 正在进行/刚结束的实时回合（最新在前）
  const turns = useMemo<TurnMeta[]>(() => {
    const map = new Map<string, TurnMeta>()
    for (const trace of historyTurns) map.set(trace.turn_id, turnTraceToMeta(trace))
    const live = state.turnMeta
    if (live?.turnId) {
      const existing = map.get(live.turnId)
      map.set(
        live.turnId,
        existing
          ? {
              ...existing,
              ...live,
              startedAtUs: live.startedAtUs || existing.startedAtUs,
              endedAtUs: live.endedAtUs ?? existing.endedAtUs,
              summary: live.summary ?? existing.summary,
              turn: live.turn ?? existing.turn,
              truncated: live.truncated ?? existing.truncated,
              droppedSpans: live.droppedSpans ?? existing.droppedSpans,
              legacy: live.legacy ?? existing.legacy,
            }
          : live,
      )
    }
    return [...map.values()].sort((a, b) => {
      if (b.startedAtUs !== a.startedAtUs) return b.startedAtUs - a.startedAtUs
      return (b.turn ?? 0) - (a.turn ?? 0)
    })
  }, [historyTurns, state.turnMeta])

  const effectiveSelectedId = useMemo(() => {
    if (selectedTurnId && turns.some((t) => t.turnId === selectedTurnId)) return selectedTurnId
    if (liveTurnId && turns.some((t) => t.turnId === liveTurnId)) return liveTurnId
    return turns[0]?.turnId ?? ''
  }, [selectedTurnId, turns, liveTurnId])

  const selectedLive = Boolean(effectiveSelectedId) && effectiveSelectedId === liveTurnId
  const selectedHistoryTurn = useMemo(
    () =>
      effectiveSelectedId && !selectedLive
        ? historyTurns.find((t) => t.turn_id === effectiveSelectedId) ?? null
        : null,
    [effectiveSelectedId, selectedLive, historyTurns],
  )
  const selectedMeta = useMemo(
    () => turns.find((t) => t.turnId === effectiveSelectedId) ?? null,
    [turns, effectiveSelectedId],
  )
  const displayMeta = useMemo(
    () =>
      selectedHistoryTurn
        ? selectedMeta ?? turnTraceToMeta(selectedHistoryTurn)
        : state.turnMeta ?? selectedMeta,
    [selectedHistoryTurn, selectedMeta, state.turnMeta],
  )
  const displaySpans = useMemo(
    () => (selectedHistoryTurn ? selectedHistoryTurn.spans ?? [] : state.spans),
    [selectedHistoryTurn, state.spans],
  )

  const viewState = useMemo<InspectorState>(() => {
    if (!selectedHistoryTurn) return state
    return {
      ...state,
      turnId: effectiveSelectedId,
      turnMeta: displayMeta,
      spans: displaySpans,
      openSpans: [],
      live: [],
    }
  }, [state, selectedHistoryTurn, effectiveSelectedId, displayMeta, displaySpans])

  // 默认展示所有回合：把历史回合的 spans 与实时回合合并后一次性建模。
  const allSpans = useMemo(() => {
    const histSpans = historyTurns.flatMap((t) => t.spans ?? [])
    return mergeSpans(state.spans, histSpans)
  }, [historyTurns, state.spans])
  const allOpenSpans = useMemo(() => state.openSpans, [state.openSpans])
  const allLive = useMemo(() => state.live, [state.live])

  const model = useMemo(
    () =>
      buildInspectorModel({
        turns,
        spans: mergeSpans(allSpans, allOpenSpans),
        live: allLive,
        toolIndex,
        nowMs: nowRef.current(),
      }),
    [turns, allSpans, allOpenSpans, allLive, toolIndex],
  )

  return {
    model,
    state: viewState,
    refresh,
    handleTraceSubscribed,
    handleTraceMessage,
    handleDone,
    handleSocketClosed,
    reset,
    pushLive,
    refreshToolIndex,
    turns,
    selectedTurnId: effectiveSelectedId,
    selectTurn: setSelectedTurnId,
  }
}
