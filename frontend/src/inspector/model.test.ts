import { describe, expect, it } from 'vitest'
import {
  buildInspectorModel,
  displayTurnStatus,
  ensureTurnMeta,
  filterCounts,
  filterInspectorRows,
  lookupTool,
  matchesFilter,
  matchesQuery,
  mergeActiveTurn,
  mergeHistoryTrace,
  mergeLiveRows,
  mergeOpenSpans,
  mergeSpans,
  mergeTraceMessage,
  mergeTurnMeta,
  peakConcurrency,
  rowId,
  toolIndexKey,
  toolPhases,
  trackSeq,
  turnTraceToMeta,
} from './model'
import type { InspectorSpan, InspectorState, LiveRow, TurnMeta } from './types'

const TURN_ID = '8f4c2a1b9d3e4f60a1b2c3d4e5f60718'
const TURN_ID_2 = 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'
const T0 = 1_766_660_000_000_000
const T1 = T0 + 60_000_000

const emptyState = (over: Partial<InspectorState> = {}): InspectorState => ({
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
  ...over,
})

const meta = (over: Partial<TurnMeta> = {}): TurnMeta => ({
  turnId: TURN_ID,
  turn: 3,
  startedAtUs: T0,
  endedAtUs: T0 + 30_700_000,
  status: 'ok',
  complete: true,
  ...over,
})

const llmSpan = (over: Partial<InspectorSpan> = {}): InspectorSpan => ({
  schema: 2,
  ts_us: T0,
  kind: 'llm',
  turn_id: TURN_ID,
  dur_us: 3_800_000,
  first_us: 620_000,
  status: 'ok',
  attrs: { iteration: 1, prompt_tokens: 4200, completion_tokens: 146 },
  ...over,
})

const toolSpan = (over: Partial<InspectorSpan> = {}): InspectorSpan => ({
  schema: 2,
  ts_us: T0 + 3_900_000,
  kind: 'tool',
  turn_id: TURN_ID,
  call_id: 'call_1',
  name: 'Read',
  dur_us: 42_000,
  status: 'ok',
  ...over,
})

const execSpan = (over: Partial<InspectorSpan> = {}): InspectorSpan => ({
  schema: 2,
  ts_us: T0 + 3_930_000,
  kind: 'tool_exec',
  turn_id: TURN_ID,
  call_id: 'call_1',
  name: 'Read',
  dur_us: 38_000,
  pre_us: 4_000,
  status: 'ok',
  ...over,
})

describe('buildInspectorModel: rows from spans', () => {
  it('maps llm / tool / approval / mcp to top-level rows and folds tool_exec', () => {
    const model = buildInspectorModel({
      turn: meta(),
      spans: [
        llmSpan(),
        toolSpan(),
        execSpan(),
        { schema: 2, ts_us: T0 + 4_000_000, kind: 'approval', turn_id: TURN_ID, dur_us: 1_400_000, status: 'ok' },
        { schema: 2, ts_us: T0 + 5_500_000, kind: 'mcp', turn_id: TURN_ID, name: 'mcp__gh__search', dur_us: 1_870_000, status: 'ok' },
        { schema: 2, ts_us: T0 + 7_000_000, kind: 'policy', turn_id: TURN_ID, dur_us: 5000, status: 'ok' },
        { schema: 2, ts_us: T0 + 7_100_000, kind: 'storage', turn_id: TURN_ID, dur_us: 2000, status: 'ok' },
      ],
    })
    expect(model.rows.map((r) => r.kind)).toEqual(['llm', 'tool', 'approval', 'mcp'])
    expect(model.rows.map((r) => r.name)).toEqual(['LLM #1', 'Read', 'Approval', 'mcp__gh__search'])
    expect(model.rows[1].id).toBe(`${TURN_ID}:tool:call_1`)
    expect(model.rows[1].callId).toBe('call_1')
    expect(model.rows[1].durationMs).toBe(42)
    expect(model.timelineTotalMs).toBe(30_700)
    expect(model.truncated).toBe(false)
    expect(model.legacy).toBe(false)
  })

  it('splits llm phases into TTFT and streaming', () => {
    const model = buildInspectorModel({ turn: meta(), spans: [llmSpan()] })
    expect(model.rows[0].phases).toEqual([
      { label: '首字 TTFT', ms: 620, tone: 'blue' },
      { label: '流式生成', ms: 3180, tone: 'mint' },
    ])
    expect(model.rows[0].tokens).toEqual({ prompt: 4200, completion: 146, cached: undefined })
    expect(model.rows[0].target).toContain('第 1 次请求')
  })

  it('splits tool phases from tool_exec + pre window', () => {
    const model = buildInspectorModel({ turn: meta(), spans: [toolSpan(), execSpan()] })
    const phases = model.rows[0].phases
    expect(phases.map((p) => p.label)).toEqual(['前置等待', '执行'])
    expect(phases[0].ms).toBe(4)
    expect(phases[1].ms).toBe(38)
    expect(phases.reduce((s, p) => s + p.ms, 0)).toBe(42)
  })

  it('subtracts overlapping approval and policy from the pre window', () => {
    const phases = toolPhases({
      tool: toolSpan({ dur_us: 100_000 }),
      exec: execSpan({ dur_us: 40_000, pre_us: 60_000 }),
      approvals: [{ ts_us: T0, kind: 'approval', dur_us: 30_000 }],
      policies: [{ ts_us: T0, kind: 'policy', dur_us: 10_000 }],
    })
    expect(phases.map((p) => p.label)).toEqual(['审批等待', '策略评估', '前置等待', '执行'])
    expect(phases.map((p) => p.ms)).toEqual([30, 10, 20, 40])
  })

  it('attributes approval/policy spans to the matching tool call_id only', () => {
    const model = buildInspectorModel({
      turn: meta(),
      spans: [
        toolSpan({ call_id: 'call_1', dur_us: 100_000 }),
        execSpan({ call_id: 'call_1', dur_us: 40_000, pre_us: 60_000 }),
        toolSpan({ call_id: 'call_2', name: 'Bash', dur_us: 90_000, ts_us: T0 + 5_000_000 }),
        execSpan({ call_id: 'call_2', name: 'Bash', dur_us: 30_000, pre_us: 60_000, ts_us: T0 + 5_030_000 }),
        { schema: 2, ts_us: T0 + 3_900_000, kind: 'approval', turn_id: TURN_ID, call_id: 'call_1', name: 'Read', dur_us: 30_000, status: 'allowed' },
        { schema: 2, ts_us: T0 + 3_900_000, kind: 'policy', turn_id: TURN_ID, call_id: 'call_1', name: 'authorize_tool', dur_us: 10_000, status: 'allowed' },
        { schema: 2, ts_us: T0 + 5_000_000, kind: 'approval', turn_id: TURN_ID, call_id: 'call_2', name: 'Bash', dur_us: 50_000, status: 'allowed' },
      ],
    })
    const first = model.rows.find((r) => r.callId === 'call_1')!
    const second = model.rows.find((r) => r.callId === 'call_2')!
    expect(first.phases.map((p) => [p.label, p.ms])).toEqual([
      ['审批等待', 30],
      ['策略评估', 10],
      ['前置等待', 20],
      ['执行', 40],
    ])
    expect(second.phases.map((p) => [p.label, p.ms])).toEqual([
      ['审批等待', 50],
      ['前置等待', 10],
      ['执行', 30],
    ])
  })

  it('never lets phases exceed tool.dur_us and shows the remainder', () => {
    const phases = toolPhases({
      tool: toolSpan({ dur_us: 50_000 }),
      exec: execSpan({ dur_us: 40_000, pre_us: 0 }),
      approvals: [],
      policies: [],
    })
    expect(phases.reduce((s, p) => s + p.ms, 0)).toBe(50)
    expect(phases[phases.length - 1].label).toBe('调度 / 回传')
  })

  it('joins tool args/content from the index by (turnId, callId)', () => {
    const index = new Map([
      [toolIndexKey(TURN_ID, 'call_1'), { name: 'Read', args: '{"file_path":"a/b.go"}', content: 'line1\nline2' }],
    ])
    const model = buildInspectorModel({ turn: meta(), spans: [toolSpan()], toolIndex: index })
    expect(model.rows[0].target).toBe('a/b.go')
    expect(model.rows[0].targetKind).toBe('file')
    expect(model.rows[0].args).toBe('{"file_path":"a/b.go"}')
    expect(model.rows[0].content).toBe('line1\nline2')
    expect(model.rows[0].sizeLabel).toBe('11 B')
  })

  it('does not join the same call_id from another turn', () => {
    const other = 'ffffffffffffffffffffffffffffffff'
    const index = new Map([
      [toolIndexKey(other, 'call_1'), { name: 'Read', args: '{"file_path":"other.go"}' }],
    ])
    const model = buildInspectorModel({ turn: meta(), spans: [toolSpan()], toolIndex: index })
    expect(model.rows[0].args).toBeUndefined()
    expect(model.rows[0].target).toBe('')
    expect(lookupTool(index, TURN_ID, 'call_1')).toBeUndefined()
  })

  it('isolates rows by turn_id', () => {
    const other = 'ffffffffffffffffffffffffffffffff'
    const model = buildInspectorModel({
      turn: meta(),
      spans: [llmSpan(), toolSpan({ turn_id: other, call_id: 'call_9' })],
    })
    expect(model.rows.map((r) => r.kind)).toEqual(['llm'])
  })

  it('uses the summary when present and falls back to spans', () => {
    const withSummary = buildInspectorModel({
      turn: meta({
        summary: {
          wall_us: 30_700_000,
          llm_us: 17_000_000,
          tool_exec_us: 4_750_000,
          mcp_us: 1_870_000,
          approval_us: 1_400_000,
          tool_max_concurrent: 2,
        },
      }),
      spans: [llmSpan(), toolSpan(), execSpan()],
    })
    expect(withSummary.stats).toMatchObject({
      llmMs: 17_000,
      toolMs: 6620,
      approvalMs: 1400,
      peakConcurrency: 2,
    })

    const fallback = buildInspectorModel({
      turn: meta(),
      spans: [
        llmSpan(),
        toolSpan(),
        execSpan(),
        execSpan({ call_id: 'call_2', ts_us: T0 + 3_940_000 }),
        { schema: 2, ts_us: T0 + 4_000_000, kind: 'approval', turn_id: TURN_ID, dur_us: 1_400_000, status: 'ok' },
      ],
    })
    expect(fallback.stats.llmMs).toBe(3800)
    expect(fallback.stats.toolMs).toBe(76)
    expect(fallback.stats.approvalMs).toBe(1400)
    expect(fallback.stats.peakConcurrency).toBe(2)
  })

  it('counts failed rows consistently with the failed filter', () => {
    const model = buildInspectorModel({
      turn: meta(),
      spans: [
        llmSpan(),
        toolSpan({ status: 'error' }),
        execSpan(),
        { schema: 2, ts_us: T0 + 5_000_000, kind: 'mcp', turn_id: TURN_ID, name: 'mcp__x', dur_us: 1000, status: 'error' },
      ],
    })
    expect(model.stats.failed).toBe(2)
    expect(filterInspectorRows(model.rows, 'failed', '')).toHaveLength(2)
    expect(model.stats.peakConcurrency).toBe(1)
  })

  it('treats ongoing turns as running even when status is unknown', () => {
    const model = buildInspectorModel({
      turn: meta({ status: 'unknown', complete: false, ongoing: true, endedAtUs: undefined }),
      spans: [llmSpan({ status: 'running', dur_us: 0 }), toolSpan({ status: 'running', dur_us: 0 })],
      nowMs: (T0 + 5_000_000) / 1000,
    })
    expect(displayTurnStatus(model.rows.length ? meta({ ongoing: true, status: 'unknown' }) : null)).toBe('running')
    expect(model.rows.every((r) => r.status === 'running')).toBe(true)
    expect(model.timelineTotalMs).toBe(5000)
  })

  it('marks still-running rows as cancelled once the turn is over', () => {
    const model = buildInspectorModel({
      turn: meta({ ongoing: false }),
      spans: [toolSpan({ status: 'running', dur_us: 0 })],
    })
    expect(model.rows[0].status).toBe('cancelled')
  })

  it('flags truncated and legacy turns', () => {
    const model = buildInspectorModel({
      turn: meta({ truncated: true, droppedSpans: 4, legacy: true }),
      spans: [],
    })
    expect(model.truncated).toBe(true)
    expect(model.legacy).toBe(true)
  })

  it('returns an empty model without a turn', () => {
    const model = buildInspectorModel({ turn: null, spans: [llmSpan()] })
    expect(model.rows).toEqual([])
    expect(model.timelineTotalMs).toBe(0)
  })

  it('computes peak concurrency over real tool_exec intervals only', () => {
    const peak = peakConcurrency([
      execSpan({ call_id: 'a', ts_us: 0, dur_us: 100 }),
      execSpan({ call_id: 'b', ts_us: 50, dur_us: 100 }),
      execSpan({ call_id: 'c', ts_us: 200, dur_us: 100 }),
      // tool span overlaps but must not count
      toolSpan({ call_id: 'd', ts_us: 0, dur_us: 1000 }),
    ])
    expect(peak).toBe(2)
  })
})

describe('buildInspectorModel: live provisional rows', () => {
  const liveTool = (over: Partial<LiveRow> = {}): LiveRow => ({
    turnId: TURN_ID,
    kind: 'tool',
    key: 'call_1',
    name: 'Read',
    tsUs: T0 + 1_000_000,
    status: 'running',
    provisional: true,
    ...over,
  })

  it('creates a provisional running row from tool_call', () => {
    const model = buildInspectorModel({
      turn: meta({ ongoing: true, complete: false, endedAtUs: undefined }),
      spans: [],
      live: [liveTool({ args: '{"file_path":"a.go"}' })],
      nowMs: (T0 + 2_000_000) / 1000,
    })
    expect(model.rows).toHaveLength(1)
    expect(model.rows[0]).toMatchObject({
      kind: 'tool',
      name: 'Read',
      status: 'running',
      provisional: true,
      authoritative: false,
    })
  })

  it('lets the authoritative span replace the provisional row', () => {
    const model = buildInspectorModel({
      turn: meta(),
      spans: [toolSpan(), execSpan()],
      live: [liveTool({ args: '{"file_path":"a.go"}' })],
    })
    expect(model.rows).toHaveLength(1)
    expect(model.rows[0].provisional).toBeUndefined()
    expect(model.rows[0].authoritative).toBe(true)
    expect(model.rows[0].durationMs).toBe(42)
    // provisional args are kept when the span has none
    expect(model.rows[0].args).toBe('{"file_path":"a.go"}')
  })

  it('creates a provisional approval row from approval_request', () => {
    const model = buildInspectorModel({
      turn: meta({ ongoing: true, complete: false, endedAtUs: undefined }),
      spans: [],
      live: [{ turnId: TURN_ID, kind: 'approval', key: 'req_1', name: 'Bash', tsUs: T0, provisional: true }],
    })
    expect(model.rows[0].kind).toBe('approval')
    expect(model.rows[0].status).toBe('running')
  })

  it('creates a running llm row for the waiting-for-model phase', () => {
    const model = buildInspectorModel({
      turn: meta({ ongoing: true, complete: false, endedAtUs: undefined }),
      spans: [],
      live: [{ turnId: TURN_ID, kind: 'llm', iteration: 2, tsUs: T0 + 4_000_000, provisional: true }],
    })
    expect(model.rows[0].name).toBe('LLM #2')
    expect(model.rows[0].status).toBe('running')
  })

  it('ignores live rows from other turns', () => {
    const model = buildInspectorModel({
      turn: meta(),
      spans: [],
      live: [liveTool({ turnId: 'ffffffffffffffffffffffffffffffff' })],
    })
    expect(model.rows).toEqual([])
  })
})

describe('mergeSpans / mergeOpenSpans / mergeLiveRows', () => {
  it('is idempotent on the same span key and keeps the end over the start', () => {
    const start = toolSpan({ status: 'running', dur_us: undefined })
    const end = toolSpan({ status: 'ok', dur_us: 42_000 })
    expect(mergeSpans([start], [end])).toEqual([end])
    expect(mergeSpans([end], [start])).toEqual([end])
    expect(mergeSpans([end], [end])).toHaveLength(1)
  })

  it('sorts merged spans by ts_us', () => {
    const merged = mergeSpans([toolSpan()], [llmSpan()])
    expect(merged.map((s) => s.kind)).toEqual(['llm', 'tool'])
  })

  it('keeps only running projections in the open snapshot', () => {
    const open = mergeOpenSpans([], [toolSpan({ status: 'running', dur_us: undefined }), toolSpan({ call_id: 'x', status: 'ok' })])
    expect(open).toHaveLength(1)
    expect(open[0].call_id).toBe('call_1')
  })

  it('merges live rows idempotently', () => {
    const a: LiveRow = { turnId: TURN_ID, kind: 'tool', key: 'c1', tsUs: 10 }
    const b: LiveRow = { turnId: TURN_ID, kind: 'tool', key: 'c1', tsUs: 10, content: 'done' }
    expect(mergeLiveRows([a], [b])).toEqual([b])
  })
})

describe('trackSeq', () => {
  it('accepts consecutive seqs in one epoch', () => {
    expect(trackSeq('e1', 0, 'e1', 1)).toEqual({ epoch: 'e1', lastSeq: 1, gap: false, newEpoch: false })
    expect(trackSeq('e1', 1, 'e1', 2).gap).toBe(false)
  })

  it('detects a gap when a seq is dropped or evicted', () => {
    const r = trackSeq('e1', 3, 'e1', 5)
    expect(r.gap).toBe(true)
    expect(r.lastSeq).toBe(5)
  })

  it('resets on a new epoch and forces a refresh', () => {
    const r = trackSeq('e1', 12, 'e2', 1)
    expect(r).toEqual({ epoch: 'e2', lastSeq: 1, gap: false, newEpoch: true })
  })

  it('ignores messages without a seq', () => {
    expect(trackSeq('e1', 4, 'e1', undefined)).toEqual({ epoch: 'e1', lastSeq: 4, gap: false, newEpoch: false })
  })
})

describe('mergeTraceMessage', () => {
  it('records turn_started and merges metadata without dropping spans', () => {
    const withSpans = emptyState({
      epoch: 'e1',
      lastSeq: 0,
      turnId: TURN_ID,
      turnMeta: meta({ startedAtUs: 0, complete: false, ongoing: true, endedAtUs: undefined }),
      spans: [llmSpan()],
    })
    const { state, gap } = mergeTraceMessage(withSpans, {
      epoch: 'e1',
      seq: 1,
      turn_id: TURN_ID,
      turn: 3,
      started_at_us: T0,
    })
    expect(gap).toBe(false)
    expect(state.turnMeta?.startedAtUs).toBe(T0)
    expect(state.turnMeta?.turn).toBe(3)
    expect(state.spans).toEqual([llmSpan()])
  })

  it('creates the turn implicitly when a span arrives before turn_started', () => {
    const { state } = mergeTraceMessage(emptyState({ epoch: 'e1' }), {
      epoch: 'e1',
      seq: 1,
      phase: 'end',
      turn_id: TURN_ID,
      span: toolSpan(),
    })
    expect(state.turnMeta?.turnId).toBe(TURN_ID)
    expect(state.turnMeta?.startedAtUs).toBe(T0 + 3_900_000)
    expect(state.spans).toHaveLength(1)

    // the late turn_started only fills in the authoritative start time
    const later = mergeTraceMessage(state, {
      epoch: 'e1',
      seq: 2,
      turn_id: TURN_ID,
      turn: 3,
      started_at_us: T0,
    })
    expect(later.state.turnMeta?.startedAtUs).toBe(T0)
    expect(later.state.turnMeta?.turn).toBe(3)
    expect(later.state.spans).toHaveLength(1)
  })

  it('keeps start spans in openSpans and moves them to spans on end', () => {
    const start = mergeTraceMessage(emptyState({ epoch: 'e1', turnId: TURN_ID, turnMeta: meta({ ongoing: true, complete: false, endedAtUs: undefined }) }), {
      epoch: 'e1',
      seq: 1,
      phase: 'start',
      turn_id: TURN_ID,
      span: toolSpan({ status: 'running', dur_us: undefined }),
    })
    expect(start.state.openSpans).toHaveLength(1)
    expect(start.state.spans).toHaveLength(0)

    const end = mergeTraceMessage(start.state, {
      epoch: 'e1',
      seq: 2,
      phase: 'end',
      turn_id: TURN_ID,
      span: toolSpan(),
    })
    expect(end.state.openSpans).toHaveLength(0)
    expect(end.state.spans).toHaveLength(1)
  })

  it('settles the turn on the turn end summary', () => {
    const base = emptyState({
      epoch: 'e1',
      turnId: TURN_ID,
      turnMeta: meta({ ongoing: true, complete: false, endedAtUs: undefined, status: 'unknown' }),
    })
    const { state, summary } = mergeTraceMessage(base, {
      epoch: 'e1',
      seq: 3,
      phase: 'end',
      turn_id: TURN_ID,
      span: {
        schema: 2,
        ts_us: T0,
        kind: 'turn',
        turn_id: TURN_ID,
        dur_us: 30_700_000,
        status: 'ok',
        summary: { wall_us: 30_700_000, llm_us: 17_000_000, tool_max_concurrent: 2 },
      },
    })
    expect(summary?.llm_us).toBe(17_000_000)
    expect(state.turnMeta).toMatchObject({
      complete: true,
      ongoing: false,
      status: 'ok',
      endedAtUs: T0 + 30_700_000,
    })
  })

  it('switches to a second turn after the first one completed', () => {
    const firstDone = emptyState({
      epoch: 'e1',
      lastSeq: 5,
      turnId: TURN_ID,
      turnMeta: meta({ complete: true, ongoing: false, status: 'ok' }),
      spans: [llmSpan()],
    })
    const started = mergeTraceMessage(firstDone, {
      epoch: 'e1',
      seq: 6,
      turn_id: TURN_ID_2,
      turn: 4,
      started_at_us: T1,
    })
    expect(started.state.turnId).toBe(TURN_ID_2)
    expect(started.state.turnMeta).toMatchObject({ turnId: TURN_ID_2, turn: 4, ongoing: true })

    const withTool = mergeTraceMessage(started.state, {
      epoch: 'e1',
      seq: 7,
      phase: 'end',
      turn_id: TURN_ID_2,
      span: toolSpan({ turn_id: TURN_ID_2, call_id: 'call_2', ts_us: T1 + 2_000_000 }),
    })
    expect(withTool.state.turnMeta?.turnId).toBe(TURN_ID_2)
    const model = buildInspectorModel({
      turn: withTool.state.turnMeta,
      spans: mergeSpans(withTool.state.spans, withTool.state.openSpans),
      live: withTool.state.live,
      toolIndex: new Map(),
    })
    expect(model.rows.map((r) => r.callId)).toContain('call_2')
  })

  it('flags a gap and needsRefresh when a seq is missing', () => {
    const base = emptyState({ epoch: 'e1', lastSeq: 1, turnId: TURN_ID, turnMeta: meta() })
    const { state, gap } = mergeTraceMessage(base, {
      epoch: 'e1',
      seq: 4,
      phase: 'end',
      turn_id: TURN_ID,
      span: toolSpan(),
    })
    expect(gap).toBe(true)
    expect(state.needsRefresh).toBe(true)
  })

  it('flags a new epoch and needsRefresh', () => {
    const base = emptyState({ epoch: 'e1', lastSeq: 9 })
    const { state, newEpoch } = mergeTraceMessage(base, {
      epoch: 'e2',
      seq: 1,
      turn_id: TURN_ID,
      turn: 3,
      started_at_us: T0,
    })
    expect(newEpoch).toBe(true)
    expect(state.epoch).toBe('e2')
    expect(state.lastSeq).toBe(1)
    expect(state.needsRefresh).toBe(true)
  })
})

describe('mergeTurnMeta / mergeActiveTurn / ensureTurnMeta', () => {
  it('creates a turn implicitly and fills it in later', () => {
    const implicit = ensureTurnMeta(null, TURN_ID, 1234)
    expect(implicit).toMatchObject({ turnId: TURN_ID, startedAtUs: 1234, ongoing: true, complete: false })
    const merged = mergeTurnMeta(implicit, { turn_id: TURN_ID, turn: 3, started_at_us: T0 })
    expect(merged).toMatchObject({ turn: 3, startedAtUs: T0, ongoing: true })
  })

  it('keeps the existing metadata when the event lacks fields', () => {
    const existing = meta({ startedAtUs: T0 })
    expect(mergeTurnMeta(existing, { turn_id: TURN_ID })).toEqual(existing)
  })

  it('switches to the new turn when turn_started has a different id', () => {
    const existing = meta({ turn: 3, startedAtUs: T0 })
    const next = mergeTurnMeta(existing, { turn_id: TURN_ID_2, turn: 4, started_at_us: T1 })
    expect(next).toMatchObject({
      turnId: TURN_ID_2,
      turn: 4,
      startedAtUs: T1,
      complete: false,
      ongoing: true,
      status: 'unknown',
    })
  })

  it('tracks a span from a second turn implicitly when turn_started was missed', () => {
    const existing = meta({ complete: true, ongoing: false })
    const state = mergeTraceMessage(
      emptyState({ epoch: 'e1', lastSeq: 1, turnId: TURN_ID, turnMeta: existing, spans: [llmSpan()] }),
      {
        epoch: 'e1',
        seq: 2,
        phase: 'end',
        turn_id: TURN_ID_2,
        span: toolSpan({ turn_id: TURN_ID_2, call_id: 'call_2', ts_us: T1 + 1_000_000 }),
      },
    ).state
    expect(state.turnMeta?.turnId).toBe(TURN_ID_2)
    expect(state.turnId).toBe(TURN_ID_2)
    expect(state.spans.some((s) => s.turn_id === TURN_ID_2)).toBe(true)
  })

  it('merges the active_turn snapshot', () => {
    const merged = mergeActiveTurn(null, { turn_id: TURN_ID, turn: 3, started_at_us: T0, status: 'running' })
    expect(merged).toMatchObject({ turnId: TURN_ID, turn: 3, startedAtUs: T0, ongoing: true })
    expect(mergeActiveTurn(merged, null)).toBe(merged)
  })
})

describe('mergeHistoryTrace', () => {
  const trace = {
    turn_id: TURN_ID,
    turn: 3,
    started_at_us: T0,
    ended_at_us: T0 + 30_700_000,
    status: 'ok',
    complete: true,
    ongoing: false,
    summary: { llm_us: 17_000_000 },
    spans: [llmSpan(), toolSpan(), execSpan()],
  }

  it('loads the latest turn and merges spans without duplicating', () => {
    const state = mergeHistoryTrace(emptyState(), [trace], { captureEnabled: false, available: true })
    expect(state.turnId).toBe(TURN_ID)
    expect(state.turnMeta?.complete).toBe(true)
    expect(state.spans).toHaveLength(3)
    expect(state.captureEnabled).toBe(false)
    expect(state.available).toBe(true)

    const again = mergeHistoryTrace(state, [trace])
    expect(again.spans).toHaveLength(3)
  })

  it('prefers the ongoing turn when no turn is selected yet', () => {
    const older = { ...trace, turn_id: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', ongoing: false }
    const active = { ...trace, turn_id: 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', ongoing: true, complete: false, status: 'unknown' }
    const state = mergeHistoryTrace(emptyState(), [active, older])
    expect(state.turnId).toBe('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb')
    expect(state.turnMeta?.ongoing).toBe(true)
  })

  it('keeps the live turn selected and merges into it', () => {
    const state = mergeHistoryTrace(emptyState({ turnId: TURN_ID, turnMeta: meta({ ongoing: true, complete: false }) }), [trace])
    expect(state.turnId).toBe(TURN_ID)
    expect(state.turnMeta?.complete).toBe(true)
  })

  it('does not let HTTP history downgrade an ongoing live turn to an older one', () => {
    const live = emptyState({
      turnId: TURN_ID_2,
      turnMeta: meta({
        turnId: TURN_ID_2,
        turn: 4,
        startedAtUs: T1,
        complete: false,
        ongoing: true,
        status: 'unknown',
        endedAtUs: undefined,
      }),
      live: [{ turnId: TURN_ID_2, kind: 'tool', key: 'call_live', name: 'Bash', tsUs: T1 + 1_000_000, status: 'running', provisional: true }],
    })
    // 后端 trace 文件此时只有上一回合（turn 1），第二回合尚未结束/落盘
    const merged = mergeHistoryTrace(live, [trace])
    expect(merged.turnId).toBe(TURN_ID_2)
    expect(merged.turnMeta?.turnId).toBe(TURN_ID_2)
    expect(merged.turnMeta?.ongoing).toBe(true)
    const model = buildInspectorModel({
      turn: merged.turnMeta,
      spans: mergeSpans(merged.spans, merged.openSpans),
      live: merged.live,
      toolIndex: new Map(),
      nowMs: T1 + 2_000_000,
    })
    expect(model.rows.some((r) => r.callId === 'call_live')).toBe(true)
  })

  it('is a no-op for an empty turn list but still records availability', () => {
    const state = mergeHistoryTrace(emptyState(), [], { available: false, captureEnabled: false })
    expect(state.available).toBe(false)
    expect(state.turnMeta).toBeNull()
  })
})

describe('filterInspectorRows', () => {
  const rows = buildInspectorModel({
    turn: meta(),
    spans: [
      llmSpan({ dur_us: 3_800_000 }),
      toolSpan({ call_id: 'slow', name: 'Bash', dur_us: 2_500_000 }),
      toolSpan({ call_id: 'fast', name: 'Read', dur_us: 42_000 }),
      toolSpan({ call_id: 'bad', name: 'Write', dur_us: 10_000, status: 'error' }),
      { schema: 2, ts_us: T0 + 9_000_000, kind: 'mcp', turn_id: TURN_ID, name: 'mcp__gh__search', dur_us: 1_870_000, status: 'ok' },
    ],
  }).rows

  it('filters by tool / failed / slow', () => {
    expect(filterInspectorRows(rows, 'tool', '').map((r) => r.callId)).toEqual(['slow', 'fast', 'bad', undefined])
    expect(filterInspectorRows(rows, 'failed', '').map((r) => r.callId)).toEqual(['bad'])
    // slow excludes LLM
    expect(filterInspectorRows(rows, 'slow', '').map((r) => r.callId)).toEqual(['slow', undefined])
    expect(matchesFilter(rows[0], 'slow')).toBe(false)
  })

  it('searches name, target, call_id and args case-insensitively', () => {
    expect(matchesQuery(rows[0], 'llm #1')).toBe(true)
    expect(matchesQuery(rows[1], 'BASH')).toBe(true)
    expect(matchesQuery(rows[1], 'slow')).toBe(true)
    expect(matchesQuery(rows[1], 'nope')).toBe(false)
    expect(matchesQuery({ ...rows[1], args: '{"command":"go test"}' }, 'GO TEST')).toBe(true)
  })

  it('counts each filter', () => {
    expect(filterCounts(rows)).toEqual({ all: 5, tool: 4, failed: 1, slow: 2 })
  })
})

describe('rowId / turnTraceToMeta', () => {
  it('builds stable ids', () => {
    expect(rowId(TURN_ID, 'tool', 'call_1', 0)).toBe(`${TURN_ID}:tool:call_1`)
    expect(rowId(TURN_ID, 'llm', 2, 0)).toBe(`${TURN_ID}:llm:2`)
    expect(rowId(TURN_ID, 'approval', undefined, 99)).toBe(`${TURN_ID}:approval:99`)
  })

  it('normalises unknown statuses', () => {
    expect(turnTraceToMeta({ turn_id: TURN_ID, started_at_us: 0, status: 'weird' }).status).toBe('unknown')
    expect(turnTraceToMeta({ turn_id: TURN_ID, started_at_us: 0, status: 'error' }).status).toBe('error')
  })
})
