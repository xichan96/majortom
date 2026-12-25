// @vitest-environment happy-dom
/**
 * useInspector 数据流测试（§5.3）：subscribe_trace 快照、seq 缺口刷新、
 * done 等待 summary / 超时兜底、重连合并、工具索引按 (turnId, callId) 关联。
 *
 * 用 mock 的 fetch 驱动 HTTP 侧（`fetchSessionTraces` / `fetchHistory`），
 * 用 hook 暴露的 handler 模拟 WS 消息。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { DONE_SUMMARY_TIMEOUT_MS, REFRESH_DEBOUNCE_MS, toolIndexFromItems, useInspector } from './useInspector'
import type { ToolIndex } from './model'
import type { TraceMessage, TraceSubscribed } from './types'

;(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const TURN_ID = '8f4c2a1b9d3e4f60a1b2c3d4e5f60718'
const T0 = 1_766_660_000_000_000

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

const traceBody = (over: Record<string, unknown> = {}) => ({
  session_id: 's-1',
  capture_enabled: true,
  available: true,
  scan_truncated: false,
  turns: [
    {
      turn_id: TURN_ID,
      turn: 3,
      started_at_us: T0,
      ended_at_us: T0 + 30_700_000,
      status: 'ok',
      complete: true,
      ongoing: false,
      summary: { wall_us: 30_700_000, llm_us: 17_000_000, tool_exec_us: 4_750_000, tool_max_concurrent: 2 },
      spans: [
        { schema: 2, ts_us: T0, kind: 'llm', turn_id: TURN_ID, dur_us: 3_800_000, first_us: 620_000, status: 'ok', attrs: { iteration: 1 } },
        { schema: 2, ts_us: T0 + 3_900_000, kind: 'tool', turn_id: TURN_ID, call_id: 'call_1', name: 'Read', dur_us: 42_000, status: 'ok' },
        { schema: 2, ts_us: T0 + 3_930_000, kind: 'tool_exec', turn_id: TURN_ID, call_id: 'call_1', name: 'Read', dur_us: 38_000, pre_us: 4_000, status: 'ok' },
      ],
    },
  ],
  ...over,
})

interface Harness {
  result: ReturnType<typeof useInspector>
  toolIndex: ToolIndex
}

let container: HTMLDivElement
let root: Root
let fetchMock: ReturnType<typeof vi.fn>
// 注意：不能用模块级 let 承接 hook 结果——vitest 的模块作用域与测试文件里的
// 局部绑定在 transform 后可能不是同一个（表现为 undefined）。用对象属性承接。
const box: { harness?: Harness } = {}
const getHarness = () => box.harness as Harness

function HarnessComponent({ toolIndex, enabled = true }: { toolIndex: ToolIndex; enabled?: boolean }) {
  const result = useInspector({ sessionId: 's-1', toolIndex, enabled })
  box.harness = { result, toolIndex }
  return null
}

async function flush() {
  await act(async () => {
    await Promise.resolve()
    await Promise.resolve()
  })
}

/** 假定时器下的推进：先推进时间，再 flush 微任务（fetch 的 Promise 链）。 */
async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
  await flush()
}

beforeEach(() => {
  fetchMock = vi.fn(async (url: string) => {
    if (url.includes('/traces')) return jsonResponse(traceBody())
    if (url.startsWith('/api/sessions/')) return jsonResponse({ messages: [] })
    return jsonResponse({})
  })
  vi.stubGlobal('fetch', fetchMock)
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(() => {
  act(() => root.unmount())
  container.remove()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('useInspector: 订阅与快照', () => {
  it('loads historical traces on mount', async () => {
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await flush()
    expect(fetchMock.mock.calls[0][0]).toBe('/api/sessions/s-1/traces?limit=10')
    expect(getHarness().result.state.turnId).toBe(TURN_ID)
    expect(getHarness().result.model.rows.map((r) => r.kind)).toEqual(['llm', 'tool'])
    expect(getHarness().result.model.stats.peakConcurrency).toBe(2)
  })

  it('resets lastSeq and forces a refresh on trace_subscribed', async () => {
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await flush()
    const callsBefore = fetchMock.mock.calls.length
    // 订阅后的强制刷新返回「无进行中回合」的持久数据（running 行只存在于快照）
    fetchMock.mockImplementation(async (url: string) => {
      if (url.includes('/traces')) {
        return jsonResponse({
          session_id: 's-1',
          capture_enabled: true,
          available: true,
          turns: [
            {
              turn_id: TURN_ID,
              turn: 3,
              started_at_us: T0,
              status: 'unknown',
              complete: false,
              ongoing: false,
              spans: [],
            },
          ],
        })
      }
      return jsonResponse({ messages: [] })
    })

    act(() => {
      getHarness().result.handleTraceSubscribed({
        type: 'trace_subscribed',
        epoch: 'e2',
        active_turn: { turn_id: TURN_ID, turn: 3, started_at_us: T0, status: 'running' },
        open_spans: [
          { schema: 2, ts_us: T0 + 5_000_000, kind: 'tool', turn_id: TURN_ID, call_id: 'call_live', name: 'Bash', status: 'running' },
        ],
      } satisfies TraceSubscribed)
    })
    await flush()
    // 新订阅强制刷新（scheduleRefresh(0) 走一次宏任务）
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 5))
    })
    await flush()
    expect(getHarness().result.state.epoch).toBe('e2')
    expect(getHarness().result.state.lastSeq).toBe(0)
    expect(fetchMock.mock.calls.length).toBeGreaterThan(callsBefore)
    // open_spans 恢复进行中的行（快照里的 running 行）
    expect(getHarness().result.state.live.some((r) => r.key === 'call_live')).toBe(true)
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_live')).toBe(true)
  })

  it('recovers the active turn from the snapshot without dropping existing spans', async () => {
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await flush()
    act(() => {
      getHarness().result.handleTraceSubscribed({
        type: 'trace_subscribed',
        epoch: 'e2',
        active_turn: { turn_id: TURN_ID, turn: 3, started_at_us: T0, status: 'running' },
        open_spans: [],
      })
    })
    expect(getHarness().result.state.turnMeta?.turnId).toBe(TURN_ID)
    expect(getHarness().result.state.spans).toHaveLength(3)
  })

  it('handles turn_started after spans already arrived', async () => {
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await flush()
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e2', active_turn: null, open_spans: [] })
    })
    // 先到 span（隐式建回合）
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'trace',
        epoch: 'e2',
        seq: 1,
        phase: 'end',
        turn_id: TURN_ID,
        span: { schema: 2, ts_us: T0 + 9_000_000, kind: 'tool', turn_id: TURN_ID, call_id: 'call_2', name: 'Grep', dur_us: 5_000, status: 'ok' },
      } satisfies TraceMessage)
    })
    expect(getHarness().result.state.spans.some((s) => s.call_id === 'call_2')).toBe(true)
    // 后到 turn_started：只补元数据，不覆盖已有 span
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'turn_started',
        epoch: 'e2',
        seq: 2,
        turn_id: TURN_ID,
        turn: 3,
        started_at_us: T0,
      } satisfies TraceMessage)
    })
    expect(getHarness().result.state.turnMeta?.startedAtUs).toBe(T0)
    expect(getHarness().result.state.spans.some((s) => s.call_id === 'call_2')).toBe(true)
  })
})

describe('useInspector: seq 缺口与刷新', () => {
  it('debounces one HTTP refresh when a seq gap is detected', async () => {
    vi.useFakeTimers()
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await advance(0)
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e2', active_turn: null, open_spans: [] })
    })
    await advance(REFRESH_DEBOUNCE_MS + 10)
    const before = fetchMock.mock.calls.length

    // seq 1 正常，seq 3 是缺口（2 被丢弃）
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'trace',
        epoch: 'e2',
        seq: 1,
        phase: 'end',
        turn_id: TURN_ID,
        span: { schema: 2, ts_us: T0 + 1_000_000, kind: 'tool', turn_id: TURN_ID, call_id: 'a', name: 'A', dur_us: 1000, status: 'ok' },
      })
    })
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'trace',
        epoch: 'e2',
        seq: 3,
        phase: 'end',
        turn_id: TURN_ID,
        span: { schema: 2, ts_us: T0 + 2_000_000, kind: 'tool', turn_id: TURN_ID, call_id: 'b', name: 'B', dur_us: 1000, status: 'ok' },
      })
    })
    expect(getHarness().result.state.needsRefresh).toBe(true)
    await advance(REFRESH_DEBOUNCE_MS + 10)
    expect(fetchMock.mock.calls.length).toBe(before + 1)
    expect(getHarness().result.state.needsRefresh).toBe(false)
  })

  it('does not refresh when seqs are consecutive', async () => {
    vi.useFakeTimers()
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await advance(0)
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e2', active_turn: null, open_spans: [] })
    })
    await advance(REFRESH_DEBOUNCE_MS + 10)
    const before = fetchMock.mock.calls.length
    for (const seq of [1, 2]) {
      act(() => {
        getHarness().result.handleTraceMessage({
          type: 'trace',
          epoch: 'e2',
          seq,
          phase: 'end',
          turn_id: TURN_ID,
          span: { schema: 2, ts_us: T0 + seq * 1_000_000, kind: 'tool', turn_id: TURN_ID, call_id: `c${seq}`, name: 'X', dur_us: 1000, status: 'ok' },
        })
      })
    }
    await advance(REFRESH_DEBOUNCE_MS + 10)
    expect(fetchMock.mock.calls.length).toBe(before)
  })
})

describe('useInspector: done 等待与结算', () => {
  it('settles rows when the turn end summary arrives before the timeout', async () => {
    vi.useFakeTimers()
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await advance(0)
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e2', active_turn: null, open_spans: [] })
    })
    await advance(REFRESH_DEBOUNCE_MS + 10)

    act(() => {
      getHarness().result.handleDone(TURN_ID)
    })
    // done 不立刻取消 running 行
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'trace',
        epoch: 'e2',
        seq: 1,
        phase: 'end',
        turn_id: TURN_ID,
        span: {
          schema: 2,
          ts_us: T0,
          kind: 'turn',
          turn_id: TURN_ID,
          dur_us: 30_700_000,
          status: 'ok',
          summary: { wall_us: 30_700_000, llm_us: 17_000_000 },
        },
      })
    })
    expect(getHarness().result.state.turnMeta?.complete).toBe(true)
    expect(getHarness().result.state.turnMeta?.status).toBe('ok')
    // summary 到达后不再触发超时刷新
    const before = fetchMock.mock.calls.length
    await advance(DONE_SUMMARY_TIMEOUT_MS + 50)
    expect(fetchMock.mock.calls.length).toBe(before)
  })

  it('marks running rows unfinished after the done timeout without a summary', async () => {
    vi.useFakeTimers()
    let calls = 0
    fetchMock.mockImplementation(async (url: string) => {
      if (url.includes('/traces')) {
        calls += 1
        // 首次挂载：进行中回合；之后的刷新：仍没有 turn end summary（complete=false）
        const ongoing = calls === 1
        return jsonResponse({
          session_id: 's-1',
          capture_enabled: true,
          available: true,
          turns: [
            {
              turn_id: TURN_ID,
              turn: 3,
              started_at_us: T0,
              status: 'unknown',
              complete: false,
              ongoing,
              spans: [
                { schema: 2, ts_us: T0, kind: 'tool', turn_id: TURN_ID, call_id: 'call_1', name: 'Read', dur_us: 0, status: 'running' },
              ],
            },
          ],
        })
      }
      return jsonResponse({ messages: [] })
    })
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await advance(0)
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e2', active_turn: null, open_spans: [] })
    })
    await advance(REFRESH_DEBOUNCE_MS + 10)
    expect(getHarness().result.model.rows[0].status).toBe('running')

    act(() => {
      getHarness().result.handleDone(TURN_ID)
    })
    await advance(DONE_SUMMARY_TIMEOUT_MS + 50)
    // 刷新回来仍没有 turn end summary：running 行标为未完成
    expect(getHarness().result.model.rows[0].status).toBe('cancelled')
  })

  it('marks running rows unfinished immediately when the socket closes', async () => {
    vi.useFakeTimers()
    // 进行中的回合：订阅后的刷新返回 ongoing=false 的「已结束」回合，running 行来自实时 start
    fetchMock.mockImplementation(async (url: string) => {
      if (url.includes('/traces')) {
        return jsonResponse({
          session_id: 's-1',
          capture_enabled: true,
          available: true,
          turns: [
            {
              turn_id: TURN_ID,
              turn: 3,
              started_at_us: T0,
              status: 'unknown',
              complete: false,
              ongoing: true,
              spans: [],
            },
          ],
        })
      }
      return jsonResponse({ messages: [] })
    })
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await advance(0)
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e2', active_turn: null, open_spans: [] })
    })
    // 等订阅后的强制刷新落地，避免它覆盖随后写入的 running 行
    await advance(REFRESH_DEBOUNCE_MS + 10)
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'trace',
        epoch: 'e2',
        seq: 1,
        phase: 'start',
        turn_id: TURN_ID,
        span: { schema: 2, ts_us: T0 + 5_000_000, kind: 'tool', turn_id: TURN_ID, call_id: 'live', name: 'Bash', status: 'running' },
      })
    })
    expect(getHarness().result.model.rows.some((r) => r.callId === 'live' && r.status === 'running')).toBe(true)
    act(() => {
      getHarness().result.handleSocketClosed()
    })
    await flush()
    expect(getHarness().result.model.rows.some((r) => r.callId === 'live' && r.status === 'cancelled')).toBe(true)
  })
})

describe('useInspector: 第二回合追踪', () => {
  const TURN_ID_2 = 'cccccccccccccccccccccccccccccccc'
  const T1 = T0 + 60_000_000

  it('switches to the second turn and keeps tracking tools even if HTTP only has the first turn', async () => {
    vi.useFakeTimers()
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await advance(0)
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e2', active_turn: null, open_spans: [] })
    })
    await advance(REFRESH_DEBOUNCE_MS + 10)

    // 第二回合开始
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'turn_started',
        epoch: 'e2',
        seq: 1,
        turn_id: TURN_ID_2,
        turn: 4,
        started_at_us: T1,
      } satisfies TraceMessage)
    })
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'trace',
        epoch: 'e2',
        seq: 2,
        phase: 'start',
        turn_id: TURN_ID_2,
        span: { schema: 2, ts_us: T1 + 1_000_000, kind: 'tool', turn_id: TURN_ID_2, call_id: 'call_2', name: 'Read', status: 'running' },
      } satisfies TraceMessage)
    })
    act(() => {
      getHarness().result.handleTraceMessage({
        type: 'trace',
        epoch: 'e2',
        seq: 3,
        phase: 'end',
        turn_id: TURN_ID_2,
        span: { schema: 2, ts_us: T1 + 1_000_000, kind: 'tool', turn_id: TURN_ID_2, call_id: 'call_2', name: 'Read', dur_us: 42_000, status: 'ok' },
      } satisfies TraceMessage)
    })
    expect(getHarness().result.state.turnId).toBe(TURN_ID_2)
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_2' && r.turnId === TURN_ID_2)).toBe(true)

    // 此时 HTTP 刷新仍只返回第一回合（第二回合尚未落盘/结束）：不能把当前回合改回旧回合
    await act(async () => {
      await getHarness().result.refresh()
    })
    await flush()
    expect(getHarness().result.state.turnId).toBe(TURN_ID_2)
    expect(getHarness().result.state.turnMeta?.turnId).toBe(TURN_ID_2)
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_2')).toBe(true)
  })
})

describe('useInspector: 多回合切换', () => {
  const TURN_ID_2 = 'dddddddddddddddddddddddddddddddd'
  const T1 = T0 + 60_000_000

  it('lists turns, switches to a historical turn, and keeps live updates separate', async () => {
    const twoTurns = {
      session_id: 's-1',
      capture_enabled: true,
      available: true,
      turns: [
        {
          turn_id: TURN_ID_2,
          turn: 4,
          started_at_us: T1,
          ended_at_us: T1 + 1_000_000,
          status: 'ok',
          complete: true,
          ongoing: false,
          spans: [
            { schema: 2, ts_us: T1, kind: 'llm', turn_id: TURN_ID_2, dur_us: 100_000, status: 'ok', attrs: { iteration: 1 } },
            { schema: 2, ts_us: T1 + 200_000, kind: 'tool', turn_id: TURN_ID_2, call_id: 'call_2', name: 'Bash', dur_us: 300_000, status: 'ok' },
          ],
        },
        {
          turn_id: TURN_ID,
          turn: 3,
          started_at_us: T0,
          ended_at_us: T0 + 1_000_000,
          status: 'ok',
          complete: true,
          ongoing: false,
          spans: [
            { schema: 2, ts_us: T0, kind: 'tool', turn_id: TURN_ID, call_id: 'call_1', name: 'Read', dur_us: 42_000, status: 'ok' },
          ],
        },
      ],
    }
    fetchMock.mockImplementation(async (url: string) => {
      if (url.includes('/traces')) return jsonResponse(twoTurns)
      return jsonResponse({ messages: [] })
    })
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await flush()
    expect(getHarness().result.turns.map((t) => t.turnId)).toEqual([TURN_ID_2, TURN_ID])
    expect(getHarness().result.selectedTurnId).toBe(TURN_ID_2)
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_2')).toBe(true)

    act(() => getHarness().result.selectTurn(TURN_ID))
    expect(getHarness().result.selectedTurnId).toBe(TURN_ID)
    expect(getHarness().result.state.turnId).toBe(TURN_ID)
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_1')).toBe(true)
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_2')).toBe(false)

    // A new live turn appears while the user is inspecting an older turn: keep the user's selection.
    act(() => {
      getHarness().result.handleTraceSubscribed({ type: 'trace_subscribed', epoch: 'e3', active_turn: null, open_spans: [] })
      getHarness().result.handleTraceMessage({
        type: 'turn_started',
        epoch: 'e3',
        seq: 1,
        turn_id: 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee',
        turn: 5,
        started_at_us: T1 + 10_000_000,
      } satisfies TraceMessage)
    })
    expect(getHarness().result.selectedTurnId).toBe(TURN_ID)
    expect(getHarness().result.turns.map((t) => t.turnId)).toContain('eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee')
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_1')).toBe(true)

    act(() => getHarness().result.selectTurn('eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'))
    expect(getHarness().result.selectedTurnId).toBe('eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee')
  })
})

describe('useInspector: 重连增量合并不覆盖 timeline', () => {
  it('merges spans idempotently across repeated refreshes', async () => {
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await flush()
    const firstRows = getHarness().result.model.rows.map((r) => r.id)
    await act(async () => {
      await getHarness().result.refresh()
    })
    await flush()
    expect(getHarness().result.model.rows.map((r) => r.id)).toEqual(firstRows)
    expect(getHarness().result.state.spans).toHaveLength(3)
  })

  it('keeps the live provisional row when the authoritative span has not arrived', async () => {
    await act(async () => {
      root.render(<HarnessComponent toolIndex={new Map()} />)
    })
    await flush()
    act(() => {
      getHarness().result.pushLive({
        turnId: TURN_ID,
        kind: 'tool',
        key: 'call_live',
        name: 'Bash',
        tsUs: T0 + 4_000_000,
        status: 'running',
        provisional: true,
      })
    })
    expect(getHarness().result.model.rows.some((r) => r.callId === 'call_live' && r.provisional)).toBe(true)
  })
})

describe('toolIndexFromItems', () => {
  it('indexes only items with a turnId, keyed by (turnId, callId)', () => {
    const index = toolIndexFromItems([
      { kind: 'tool', id: 'call_1', name: 'Read', status: 'completed', turnId: TURN_ID, args: '{"file_path":"a.go"}' },
      { kind: 'tool', id: 'call_2', name: 'Bash', status: 'completed' },
      { kind: 'user', id: 'u1', content: 'hi' },
    ])
    expect([...index.keys()]).toEqual([`${TURN_ID}:call_1`])
    expect(index.get(`${TURN_ID}:call_1`)?.name).toBe('Read')
  })
})
