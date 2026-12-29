/**
 * Inspector 纯函数模型（§5.2 / §5.3）。不依赖 React 与 DOM。
 *
 * 职责：
 * 1. `buildInspectorModel`：turn 元数据 + spans + 实时 provisional 行 → 行模型 / 统计 / 时间轴。
 * 2. `mergeTraceMessage`：按 `(epoch, seq)` 记录，检测 seq 缺口；同 span 幂等合并。
 * 3. `mergeTurnMeta`：到达顺序规则（任何带 turn_id 的事件可隐式建回合；`turn_started`
 *    只补充元数据，不覆盖已有 span / 行）。
 * 4. `filterInspectorRows`：筛选 / 搜索口径（§3.5）。
 *
 * 工具参数 / 结果按 `(turnId, callId)` 从独立工具索引关联，禁止只按 call_id 查找。
 */
import { describeToolStep } from '../toolGroups'
import { formatBytes } from '../toolFormat'
import { t } from '../i18n'
import type {
  ActiveTurn,
  InspectorModel,
  InspectorRow,
  InspectorSpan,
  InspectorStats,
  InspectorState,
  LiveRow,
  RowStatus,
  TurnMeta,
  TurnStatus,
  TurnSummary,
} from './types'
import { formatPct, formatRowMs, phaseBarPct, usToMs } from './format'

/** 工具索引条目（`App.tsx` 维护，按 `${turnId}:${callId}` 建 Map）。 */
export interface ToolIndexEntry {
  name?: string
  args?: string
  content?: string
  summary?: string
  status?: string
  /** 客户端收到 tool_call 的时间（ms）。 */
  startedAt?: number
  endedAt?: number
}

export type ToolIndex = Map<string, ToolIndexEntry>

/** 工具索引 key：`${turnId}:${callId}`（禁止只用 call_id）。 */
export function toolIndexKey(turnId: string, callId: string): string {
  return `${turnId}:${callId}`
}

/** 从工具索引取条目（缺 turnId 或 callId 时返回 undefined，不猜测）。 */
export function lookupTool(
  index: ToolIndex | undefined,
  turnId: string | undefined,
  callId: string | undefined,
): ToolIndexEntry | undefined {
  if (!index || !turnId || !callId) return undefined
  return index.get(toolIndexKey(turnId, callId))
}

/** 该工具调用是否属于后台任务：background_task 工具，或带 run_in_background 的 Bash。 */
export function isBackgroundTaskCall(name: string, args?: string): boolean {
  if (name === 'background_task') return true
  if (name !== 'Bash' || !args) return false
  try {
    const parsed = JSON.parse(args) as Record<string, unknown>
    return parsed?.run_in_background === true || parsed?.background === true
  } catch {
    return false
  }
}

export interface BuildModelInput {
  /** 单个回合（旧调用方式）。 */
  turn?: TurnMeta | null
  /** 多个回合（默认展示所有回合）；与 `turn` 二选一，`turns` 优先。 */
  turns?: TurnMeta[]
  spans: InspectorSpan[]
  live?: LiveRow[]
  toolIndex?: ToolIndex
  /** 用于算进行中回合的 totalUs；默认 Date.now()。 */
  nowMs?: number
}

const TOP_KINDS = new Set(['llm', 'tool', 'approval', 'mcp'])

/** 是否顶层行 kind（tool_exec / policy / storage / turn 折叠或忽略）。 */
export function isTopKind(kind: string): boolean {
  return TOP_KINDS.has(kind)
}

/** 状态显示优先级：`ongoing` 覆盖 `unknown` 显示为 running。 */
export function displayTurnStatus(turn: TurnMeta | null): TurnStatus | 'running' {
  if (!turn) return 'unknown'
  if (turn.ongoing) return 'running'
  return normalizeTurnStatus(turn.status)
}

export function normalizeTurnStatus(status: string | undefined): TurnStatus {
  if (status === 'ok' || status === 'error' || status === 'cancelled') return status
  return 'unknown'
}

function spanStatus(status: string | undefined, ongoing: boolean): RowStatus {
  if (ongoing) return 'running'
  if (status === 'error') return 'error'
  if (status === 'cancelled') return 'cancelled'
  if (status === 'running') return 'running'
  return 'ok'
}

function spanEndUs(span: InspectorSpan): number {
  return span.ts_us + (span.dur_us ?? 0)
}

/** 行 id：`${turnId}:${kind}:${callId || iteration/ts}`。 */
export function rowId(turnId: string, kind: string, key: string | number | undefined, tsUs: number): string {
  const suffix = key !== undefined && key !== '' ? String(key) : String(tsUs)
  return `${turnId}:${kind}:${suffix}`
}

/** LLM 行的 iteration（attrs.iteration 优先，其次按 ts 排序的序号）。 */
function llmIteration(span: InspectorSpan, fallback: number): number {
  const raw = span.attrs?.iteration
  if (typeof raw === 'number' && Number.isFinite(raw)) return raw
  if (typeof raw === 'string' && raw.trim() !== '' && Number.isFinite(Number(raw))) return Number(raw)
  return fallback
}

function attrNumber(span: InspectorSpan, ...keys: string[]): number | undefined {
  for (const key of keys) {
    const raw = span.attrs?.[key]
    if (typeof raw === 'number' && Number.isFinite(raw)) return raw
  }
  return undefined
}

function tokensOf(span: InspectorSpan): InspectorRow['tokens'] | undefined {
  const prompt = span.in_tokens ?? attrNumber(span, 'prompt_tokens', 'in_tokens')
  const completion = span.out_tokens ?? attrNumber(span, 'completion_tokens', 'out_tokens')
  const cached = span.cached_tokens ?? attrNumber(span, 'cached_tokens')
  if (prompt === undefined && completion === undefined && cached === undefined) return undefined
  return { prompt, completion, cached }
}

function llmTarget(span: InspectorSpan, iteration: number): string {
  const parts: string[] = []
  const model = typeof span.attrs?.model === 'string' ? span.attrs.model : span.name
  if (model) parts.push(model)
  parts.push(t('第 {n} 次请求', { n: iteration }))
  const tokens = tokensOf(span)
  if (tokens?.prompt !== undefined || tokens?.completion !== undefined) {
    parts.push(`↑${tokens.prompt ?? 0} ↓${tokens.completion ?? 0}`)
  }
  return parts.join(' · ')
}

function llmPhases(span: InspectorSpan): InspectorRow['phases'] {
  const durMs = usToMs(span.dur_us)
  const firstMs = usToMs(span.first_us)
  if (firstMs <= 0) return durMs > 0 ? [{ label: t('生成'), ms: durMs, tone: 'blue' }] : []
  const rest = Math.max(0, durMs - firstMs)
  const phases = [{ label: t('首字 TTFT'), ms: firstMs, tone: 'blue' }]
  if (rest > 0) phases.push({ label: t('流式生成'), ms: rest, tone: 'mint' })
  return phases
}

interface ToolPhaseInput {
  tool: InspectorSpan
  exec?: InspectorSpan
  approvals: InspectorSpan[]
  policies: InspectorSpan[]
}

/**
 * 工具行阶段拆解（§3.3）：`tool_exec.dur_us` 是真实执行区间，`pre_us` 是前置窗口；
 * 与时间重叠的 `approval` / `policy` 细分；阶段合计不超过 `tool.dur_us`。
 */
export function toolPhases({ tool, exec, approvals, policies }: ToolPhaseInput): InspectorRow['phases'] {
  const totalMs = usToMs(tool.dur_us)
  const phases: InspectorRow['phases'] = []
  let usedMs = 0
  const push = (label: string, ms: number, tone: string) => {
    if (!Number.isFinite(ms) || ms <= 0) return
    const room = Math.max(0, totalMs - usedMs)
    const clamped = Math.min(ms, room)
    if (clamped <= 0) return
    phases.push({ label, ms: clamped, tone })
    usedMs += clamped
  }

  const approvalMs = approvals.reduce((sum, a) => sum + usToMs(a.dur_us), 0)
  const policyMs = policies.reduce((sum, p) => sum + usToMs(p.dur_us), 0)
  push(t('审批等待'), approvalMs, 'amber')
  push(t('策略评估'), policyMs, 'muted')

  if (exec) {
    const execMs = usToMs(exec.dur_us)
    const preMs = usToMs(exec.pre_us) - approvalMs - policyMs
    push(t('前置等待'), preMs, 'muted')
    push(t('执行'), execMs, 'mint')
  } else if (tool.dur_us !== undefined) {
    push(t('执行'), totalMs - usedMs, 'mint')
  }

  // 多出部分（调度 / 回传）单独显示，保证阶段合计不超过 tool.dur_us
  const rest = totalMs - usedMs
  if (rest > 0.5) phases.push({ label: t('调度 / 回传'), ms: rest, tone: 'muted' })
  return phases
}

function toolTarget(name: string, args?: string, summary?: string, content?: string): {
  target: string
  targetKind?: 'file' | 'dir'
} {
  const parts = describeToolStep(name, args, summary, content)
  return { target: parts.target, targetKind: parts.targetKind }
}

function sizeLabelFor(span: InspectorSpan, entry?: ToolIndexEntry): string {
  const bytes = span.bytes ?? (entry?.content ? entry.content.length : undefined)
  if (bytes === undefined) return ''
  return formatBytes(bytes)
}

function spanIsEnd(span: { ts_us: number; dur_us?: number; status?: string }): boolean {
  return span.dur_us !== undefined || (span.status !== undefined && span.status !== 'running')
}

interface RowBuild {
  row: InspectorRow
  tsUs: number
  durUs: number
}

function buildTopRows(
  turn: TurnMeta,
  spans: InspectorSpan[],
  live: LiveRow[],
  toolIndex: ToolIndex | undefined,
  turnLabel = '',
  turnIndex = 0,
): RowBuild[] {
  const turnId = turn.turnId
  const ongoing = Boolean(turn.ongoing)
  const out: RowBuild[] = []
  const byKey = new Map<string, RowBuild>()

  const execByCall = new Map<string, InspectorSpan>()
  const approvals: InspectorSpan[] = []
  const policies: InspectorSpan[] = []
  for (const span of spans) {
    if (span.kind === 'tool_exec' && span.call_id) execByCall.set(span.call_id, span)
    else if (span.kind === 'approval') approvals.push(span)
    else if (span.kind === 'policy') policies.push(span)
  }

  const sorted = [...spans].sort((a, b) => a.ts_us - b.ts_us)
  let llmSeq = 0
  for (const span of sorted) {
    if (!isTopKind(span.kind)) continue
    if (span.turn_id && span.turn_id !== turnId) continue
    const kind = span.kind as InspectorRow['kind']
    let key: string | number | undefined
    let iteration = 0
    if (kind === 'llm') {
      llmSeq += 1
      iteration = llmIteration(span, llmSeq)
      key = iteration
    } else if (kind === 'tool' || kind === 'mcp') {
      key = span.call_id
    } else {
      key = span.call_id || `${span.ts_us}`
    }
    const id = rowId(turnId, kind, key, span.ts_us)
    const entry = kind === 'tool' || kind === 'mcp' ? lookupTool(toolIndex, turnId, span.call_id) : undefined
    const name =
      kind === 'llm'
        ? `LLM #${iteration}`
        : kind === 'approval'
          ? 'Approval'
          : span.name || entry?.name || (kind === 'mcp' ? 'MCP' : 'tool')
    let target = ''
    let targetKind: 'file' | 'dir' | undefined
    if (kind === 'llm') {
      target = llmTarget(span, iteration)
    } else if (kind === 'approval') {
      target = span.name || t('等待审批')
    } else if (kind === 'mcp') {
      target = span.name || entry?.name || span.call_id || ''
    } else {
      const parts = toolTarget(name, entry?.args, entry?.summary, entry?.content)
      target = parts.target
      targetKind = parts.targetKind
    }
    const durUs = span.dur_us ?? 0
    const phases =
      kind === 'llm'
        ? llmPhases(span)
        : kind === 'tool'
          ? toolPhases({
              tool: span,
              exec: span.call_id ? execByCall.get(span.call_id) : undefined,
              approvals: span.call_id ? approvals.filter((a) => a.call_id === span.call_id) : [],
              policies: span.call_id ? policies.filter((p) => p.call_id === span.call_id) : [],
            })
          : []
    const row: InspectorRow = {
      id,
      turnId,
      turnLabel,
      turnIndex,
      kind,
      name,
      target,
      targetKind,
      startMs: usToMs(span.ts_us - turn.startedAtUs),
      durationMs: usToMs(durUs),
      sizeLabel: sizeLabelFor(span, entry),
      status: spanStatus(span.status, ongoing && span.status === 'running'),
      background: kind === 'tool' && isBackgroundTaskCall(name, entry?.args),
      callId: span.call_id,
      args: entry?.args,
      content: entry?.content,
      phases,
      tokens: kind === 'llm' ? tokensOf(span) : undefined,
      authoritative: true,
    }
    const prev = byKey.get(id)
    if (prev) {
      // 幂等合并：end 覆盖 start（start 不覆盖 end）
      const prevIsEnd = prev.durUs > 0 || prev.row.status !== 'running'
      if (spanIsEnd(span) || !prevIsEnd) {
        byKey.set(id, { row, tsUs: span.ts_us, durUs })
        out[out.indexOf(prev)] = { row, tsUs: span.ts_us, durUs }
      }
      continue
    }
    const build = { row, tsUs: span.ts_us, durUs }
    byKey.set(id, build)
    out.push(build)
  }

  // live provisional 行：没有权威 span 时补行；有权威 span 时只补 args/content。
  for (const item of live) {
    if (item.turnId !== turnId) continue
    const kind = item.kind
    if (!isTopKind(kind)) continue
    const key = kind === 'llm' ? item.iteration : item.key
    const id = rowId(turnId, kind, key, item.tsUs)
    const existing = byKey.get(id)
    if (existing) {
      if (item.args && !existing.row.args) existing.row.args = item.args
      if (item.content && !existing.row.content) existing.row.content = item.content
      continue
    }
    const entry = kind === 'tool' || kind === 'mcp' ? lookupTool(toolIndex, turnId, item.key) : undefined
    const name =
      kind === 'llm'
        ? `LLM #${item.iteration ?? 1}`
        : kind === 'approval'
          ? 'Approval'
          : item.name || entry?.name || (kind === 'mcp' ? 'MCP' : 'tool')
    const args = item.args ?? entry?.args
    const content = item.content ?? entry?.content
    const parts = kind === 'tool' ? toolTarget(name, args, entry?.summary, content) : { target: '', targetKind: undefined }
    const target =
      kind === 'llm'
        ? llmTarget({ ts_us: item.tsUs, kind: 'llm', attrs: { iteration: item.iteration } }, item.iteration ?? 1)
        : kind === 'approval'
          ? item.name || t('等待审批')
          : parts.target || item.name || ''
    const row: InspectorRow = {
      id,
      turnId,
      turnLabel,
      turnIndex,
      kind,
      name,
      target,
      targetKind: parts.targetKind,
      startMs: usToMs(item.tsUs - turn.startedAtUs),
      durationMs: usToMs(item.durUs ?? 0),
      sizeLabel: item.bytes !== undefined ? formatBytes(item.bytes) : content ? formatBytes(content.length) : '',
      status: item.provisional && turn.ongoing ? 'running' : spanStatus(item.status, false),
      provisional: true,
      background: kind === 'tool' && isBackgroundTaskCall(name, args),
      callId: item.key,
      args,
      content,
      phases: [],
      authoritative: false,
    }
    const build = { row, tsUs: item.tsUs, durUs: item.durUs ?? 0 }
    byKey.set(id, build)
    out.push(build)
  }

  out.sort((a, b) => a.tsUs - b.tsUs)
  return out
}

/** 峰值并发：按 `tool_exec` 真实执行区间 `[ts_us, ts_us+dur_us]` 扫描。 */
export function peakConcurrency(spans: InspectorSpan[]): number {
  const events: { t: number; delta: number }[] = []
  for (const span of spans) {
    if (span.kind !== 'tool_exec') continue
    const start = span.ts_us
    const end = spanEndUs(span)
    if (!Number.isFinite(start) || !Number.isFinite(end)) continue
    events.push({ t: start, delta: 1 })
    events.push({ t: end, delta: -1 })
  }
  events.sort((a, b) => (a.t === b.t ? a.delta - b.delta : a.t - b.t))
  let current = 0
  let peak = 0
  for (const e of events) {
    current += e.delta
    if (current > peak) peak = current
  }
  return peak
}

/** 统计口径（§3.5）：summary 优先，缺失时按 spans 兜底。 */
export function computeStats(
  turn: TurnMeta,
  spans: InspectorSpan[],
  rows: InspectorRow[],
  totalMs: number,
): InspectorStats {
  const summary: TurnSummary | undefined = turn.summary
  const failed = rows.filter((r) => r.status === 'error').length

  let llmMs = usToMs(summary?.llm_us)
  if (!(llmMs > 0)) {
    llmMs = spans
      .filter((s) => s.kind === 'llm')
      .reduce((sum, s) => sum + usToMs(s.dur_us), 0)
  }
  let toolMs = usToMs(summary?.tool_exec_us) + usToMs(summary?.mcp_us)
  if (!(toolMs > 0)) {
    toolMs = spans.reduce((sum, s) => {
      if (s.kind === 'tool_exec' || s.kind === 'mcp') return sum + usToMs(s.dur_us)
      return sum
    }, 0)
  }
  let approvalMs = usToMs(summary?.approval_us)
  if (!(approvalMs > 0)) {
    approvalMs = spans
      .filter((s) => s.kind === 'approval')
      .reduce((sum, s) => sum + usToMs(s.dur_us), 0)
  }
  let peak = summary?.tool_max_concurrent ?? 0
  if (!(peak > 0)) peak = peakConcurrency(spans)

  // token 汇总：summary 优先，缺失时累加 llm span 的 in/out tokens。
  let promptTokens = summary?.prompt_tokens ?? 0
  let completionTokens = summary?.completion_tokens ?? 0
  if (!(promptTokens > 0 && completionTokens > 0)) {
    let p = 0
    let c = 0
    for (const s of spans) {
      if (s.kind !== 'llm') continue
      p += s.in_tokens ?? attrNumber(s, 'prompt_tokens', 'in_tokens') ?? 0
      c += s.out_tokens ?? attrNumber(s, 'completion_tokens', 'out_tokens') ?? 0
    }
    if (!(promptTokens > 0)) promptTokens = p
    if (!(completionTokens > 0)) completionTokens = c
  }

  return {
    totalMs, llmMs, toolMs, approvalMs, failed, peakConcurrency: peak,
    tokens: promptTokens + completionTokens, promptTokens, completionTokens,
  }
}

/** 进行中回合的时间轴总长：`max(spanEnd, now) - t0`。 */
function ongoingTotalUs(turn: TurnMeta, spans: InspectorSpan[], nowMs: number): number {
  let maxEnd = turn.startedAtUs
  for (const span of spans) maxEnd = Math.max(maxEnd, spanEndUs(span))
  const nowUs = Math.round(nowMs * 1000)
  return Math.max(0, Math.max(maxEnd, nowUs) - turn.startedAtUs)
}

/** 回合标签：优先序号，缺失时用 turnId 前 8 位。 */
export function turnLabelOf(turn: { turn?: number; turnId: string }): string {
  if (turn.turn !== undefined) return `T${turn.turn}`
  return turn.turnId ? `T${turn.turnId.slice(0, 8)}` : 'T'
}

/** 回合配色索引（按 startedAtUs 升序，循环 6 种颜色）。 */
export function turnColorIndex(turns: TurnMeta[], turnId: string): number {
  const idx = turns.findIndex((t) => t.turnId === turnId)
  return idx < 0 ? 0 : idx % 6
}

export function buildInspectorModel(input: BuildModelInput): InspectorModel {
  const { spans, live = [], toolIndex, nowMs = Date.now() } = input
  const list = (input.turns && input.turns.length > 0
    ? input.turns
    : input.turn
      ? [input.turn]
      : []
  )
    .filter((t): t is TurnMeta => Boolean(t))
    .slice()
    .sort((a, b) => a.startedAtUs - b.startedAtUs)
  if (list.length === 0) {
    return {
      rows: [],
      stats: { totalMs: 0, llmMs: 0, toolMs: 0, approvalMs: 0, failed: 0, peakConcurrency: 0, tokens: 0, promptTokens: 0, completionTokens: 0 },
      timelineTotalMs: 0,
      truncated: false,
      legacy: false,
      turns: [],
    }
  }

  const allRows: InspectorRow[] = []
  let truncated = false
  let legacy = false
  const stats: InspectorStats = {
    totalMs: 0,
    llmMs: 0,
    toolMs: 0,
    approvalMs: 0,
    failed: 0,
    peakConcurrency: 0,
    tokens: 0,
    promptTokens: 0,
    completionTokens: 0,
  }
  const allSpans: InspectorSpan[] = []
  let singleTimelineMs = 0

  list.forEach((turn, index) => {
    const turnSpans = spans.filter((s) => !s.turn_id || s.turn_id === turn.turnId)
    const totalUs =
      turn.endedAtUs !== undefined && turn.endedAtUs >= turn.startedAtUs
        ? turn.endedAtUs - turn.startedAtUs
        : ongoingTotalUs(turn, turnSpans, nowMs)
    const timelineTotalMs = usToMs(totalUs)
    singleTimelineMs = Math.max(singleTimelineMs, timelineTotalMs)
    const label = turnLabelOf(turn)
    const builds = buildTopRows(turn, turnSpans, live, toolIndex, label, index % 6)
    const rows = builds.map((b) => {
      if (b.row.status === 'running' && !turn.ongoing) {
        // 回合已结束但行仍 running：标为 cancelled（未完成）
        return { ...b.row, status: 'cancelled' as RowStatus }
      }
      return b.row
    })
    const s = computeStats(turn, turnSpans, rows, timelineTotalMs)
    stats.totalMs += s.totalMs
    stats.llmMs += s.llmMs
    stats.toolMs += s.toolMs
    stats.approvalMs += s.approvalMs
    stats.failed += s.failed
    stats.peakConcurrency = Math.max(stats.peakConcurrency, s.peakConcurrency)
    stats.tokens += s.tokens
    stats.promptTokens += s.promptTokens
    stats.completionTokens += s.completionTokens
    truncated = truncated || Boolean(turn.truncated)
    legacy = legacy || Boolean(turn.legacy)
    allRows.push(...rows)
    allSpans.push(...turnSpans)
  })

  // 多回合汇总：时间轴按各回合起始时间归一到全局时间轴
  let timelineTotalMs = singleTimelineMs
  let rows = allRows
  if (list.length > 1) {
    const firstStart = Math.min(...list.map((t) => t.startedAtUs))
    const lastEnd = Math.max(
      ...list.map((t) => t.endedAtUs ?? t.startedAtUs),
      ...allSpans.map((s) => spanEndUs(s)),
    )
    timelineTotalMs = usToMs(Math.max(0, lastEnd - firstStart))
    rows = allRows
      .map((r) => {
        const turn = list.find((t) => t.turnId === r.turnId)
        const offset = usToMs((turn?.startedAtUs ?? firstStart) - firstStart)
        return { ...r, startMs: offset + r.startMs }
      })
      .sort((a, b) => a.startMs - b.startMs)
  }

  return {
    rows,
    stats,
    timelineTotalMs,
    truncated,
    legacy,
    turns: list,
  }
}

// ---------- 到达顺序 / 合并规则 ----------

/** 任何带 `turn_id` 的事件都可隐式建回合（客户端时间仅作临时值）。 */
export function ensureTurnMeta(
  meta: TurnMeta | null,
  turnId: string,
  fallbackStartedAtUs: number,
): TurnMeta {
  if (meta && meta.turnId === turnId) return meta
  return {
    turnId,
    startedAtUs: fallbackStartedAtUs,
    status: 'unknown',
    complete: false,
    ongoing: true,
  }
}

export interface TurnStartedEvent {
  turn_id?: string
  turn?: number
  started_at_us?: number
}

/**
 * `turn_started` / `trace_subscribed.active_turn` 的合并规则：
 * 只补充 / 确认 `turn` 序号与权威 `startedAtUs`，不覆盖已有 spans / rows，不重置选中态。
 */
export function mergeTurnMeta(meta: TurnMeta | null, event: TurnStartedEvent): TurnMeta | null {
  const turnId = event.turn_id
  if (!turnId) return meta
  const startedAtUs =
    event.started_at_us !== undefined && event.started_at_us > 0
      ? event.started_at_us
      : undefined
  // 新回合：切换到新的元数据。旧回合的 spans 仍保留在 state 中，但渲染时按
  // turn_id 过滤；不能忽略新回合，否则第二回合起 Inspector 会一直停在旧回合。
  if (meta && meta.turnId !== turnId) {
    return {
      turnId,
      turn: event.turn,
      startedAtUs: startedAtUs ?? 0,
      status: 'unknown',
      complete: false,
      ongoing: true,
    }
  }
  const base: TurnMeta =
    meta ??
    {
      turnId,
      startedAtUs: startedAtUs ?? 0,
      status: 'unknown',
      complete: false,
      ongoing: true,
    }
  return {
    ...base,
    turn: event.turn ?? base.turn,
    startedAtUs: startedAtUs ?? base.startedAtUs,
    ongoing: base.complete ? base.ongoing : true,
  }
}

/** 把 `ActiveTurn` 快照并入 turn 元数据。 */
export function mergeActiveTurn(meta: TurnMeta | null, active: ActiveTurn | null | undefined): TurnMeta | null {
  if (!active || !active.turn_id) return meta
  return mergeTurnMeta(meta, {
    turn_id: active.turn_id,
    turn: active.turn,
    started_at_us: active.started_at_us,
  })
}

/** 把 `TurnTrace`（HTTP 历史）转成 `TurnMeta` + spans。 */
export function turnTraceToMeta(trace: {
  turn_id: string
  turn?: number
  started_at_us: number
  ended_at_us?: number
  status?: string
  complete?: boolean
  ongoing?: boolean
  legacy?: boolean
  truncated?: boolean
  dropped_spans?: number
  summary?: TurnSummary
}): TurnMeta {
  return {
    turnId: trace.turn_id,
    turn: trace.turn,
    startedAtUs: trace.started_at_us,
    endedAtUs: trace.ended_at_us,
    status: normalizeTurnStatus(trace.status),
    complete: Boolean(trace.complete),
    ongoing: Boolean(trace.ongoing),
    truncated: trace.truncated,
    droppedSpans: trace.dropped_spans,
    legacy: trace.legacy,
    summary: trace.summary,
  }
}

/** span 幂等 key：`(turn_id, kind, call_id, iteration, ts_us)`。 */
export function spanKey(span: InspectorSpan): string {
  const iteration =
    span.attrs && typeof span.attrs.iteration === 'number' ? String(span.attrs.iteration) : ''
  return [span.turn_id ?? '', span.kind, span.call_id ?? '', iteration, String(span.ts_us)].join('|')
}

/** 合并 spans：同 key 幂等（end 覆盖 start，start 不覆盖 end），按 ts 升序。 */
export function mergeSpans(existing: InspectorSpan[], incoming: InspectorSpan[]): InspectorSpan[] {
  const map = new Map<string, InspectorSpan>()
  for (const span of existing) map.set(spanKey(span), span)
  for (const span of incoming) {
    const key = spanKey(span)
    const prev = map.get(key)
    if (!prev) {
      map.set(key, span)
      continue
    }
    const prevEnd = spanIsEnd(prev)
    const nextEnd = spanIsEnd(span)
    if (nextEnd || !prevEnd) map.set(key, span)
  }
  return [...map.values()].sort((a, b) => a.ts_us - b.ts_us)
}

/** 合并 open_spans 快照（只保留 phase=start 的 running 投影）。 */
export function mergeOpenSpans(existing: InspectorSpan[], snapshot: InspectorSpan[] | undefined): InspectorSpan[] {
  return mergeSpans(existing, (snapshot ?? []).filter((s) => s.status === 'running' || s.dur_us === undefined))
}

/** 合并 live provisional 行（同 key 幂等，后到的覆盖）。 */
export function mergeLiveRows(existing: LiveRow[], incoming: LiveRow[]): LiveRow[] {
  const keyOf = (r: LiveRow) => `${r.turnId}|${r.kind}|${r.iteration ?? r.key ?? ''}`
  const map = new Map<string, LiveRow>()
  for (const r of existing) map.set(keyOf(r), r)
  for (const r of incoming) map.set(keyOf(r), r)
  return [...map.values()].sort((a, b) => a.tsUs - b.tsUs)
}

export interface SeqResult {
  epoch: string
  lastSeq: number
  gap: boolean
  /** 新 epoch（订阅/重连）需要强制刷新。 */
  newEpoch: boolean
}

/**
 * 按 `(epoch, seq)` 记录并检测缺口（§4.3 / §5.2）。
 * - 新 epoch：重置 `lastSeq = 0`，`newEpoch = true`；
 * - 同 epoch 下 `seq !== lastSeq + 1` 视为缺口（入队丢弃 / 驱逐都会产生缺口）。
 */
export function trackSeq(prevEpoch: string, prevSeq: number, epoch: string | undefined, seq: number | undefined): SeqResult {
  const nextEpoch = epoch || prevEpoch
  if (nextEpoch !== prevEpoch) {
    return { epoch: nextEpoch, lastSeq: seq ?? 0, gap: false, newEpoch: true }
  }
  if (seq === undefined || !Number.isFinite(seq)) {
    return { epoch: nextEpoch, lastSeq: prevSeq, gap: false, newEpoch: false }
  }
  const gap = seq !== prevSeq + 1
  return { epoch: nextEpoch, lastSeq: seq, gap, newEpoch: false }
}

export interface TraceMergeInput {
  epoch?: string
  seq?: number
  phase?: 'start' | 'end'
  turn_id?: string
  span?: InspectorSpan
  turn?: number
  started_at_us?: number
}

export interface TraceMergeResult {
  state: InspectorState
  gap: boolean
  newEpoch: boolean
  /** 该回合的 turn end summary 到达（可用 span.summary 结算）。 */
  summary?: TurnSummary
  /** 收到 span 的 kind（调用方用于更新工具索引等）。 */
  kind?: string
}

/**
 * 合并一条 trace 通道消息（`trace` / `turn_started`）。
 * 纯函数：返回新的 state 与缺口 / 新 epoch 标记。
 */
export function mergeTraceMessage(
  state: InspectorState,
  msg: TraceMergeInput,
  _nowMs = Date.now(),
): TraceMergeResult {
  const seq = trackSeq(state.epoch, state.lastSeq, msg.epoch, msg.seq)
  const next: InspectorState = { ...state, epoch: seq.epoch, lastSeq: seq.lastSeq }
  if (seq.gap || seq.newEpoch) next.needsRefresh = true

  if (msg.started_at_us !== undefined || (msg.turn !== undefined && !msg.span)) {
    const meta = mergeTurnMeta(next.turnMeta, {
      turn_id: msg.turn_id,
      turn: msg.turn,
      started_at_us: msg.started_at_us,
    })
    if (meta) {
      next.turnMeta = meta
      next.turnId = meta.turnId
    }
    return { state: next, gap: seq.gap, newEpoch: seq.newEpoch }
  }

  const span = msg.span
  if (!span) return { state: next, gap: seq.gap, newEpoch: seq.newEpoch }

  const turnId = msg.turn_id || span.turn_id
  if (turnId) {
    // 其他回合的 span：旧回合的迟到 span 忽略；新回合（或旧回合已结束）的
    // span 隐式切换到该回合，避免 turn_started 丢失时整轮数据被丢弃。
    if (next.turnMeta && next.turnMeta.turnId !== turnId) {
      const previousDone = next.turnMeta.complete || !next.turnMeta.ongoing
      const newerSpan = previousDone || span.ts_us >= next.turnMeta.startedAtUs
      if (!newerSpan) {
        return { state: next, gap: seq.gap, newEpoch: seq.newEpoch, kind: span.kind }
      }
    }
    const meta = ensureTurnMeta(next.turnMeta, turnId, span.ts_us)
    next.turnMeta = meta
    next.turnId = meta.turnId
  }

  if (span.kind === 'turn') {
    // turn summary：结算回合
    const summary = span.summary
    const meta = next.turnMeta
    if (meta) {
      const endedAtUs = span.ts_us + (span.dur_us ?? 0)
      next.turnMeta = {
        ...meta,
        endedAtUs,
        complete: true,
        ongoing: false,
        status: normalizeTurnStatus(span.status ?? summary?.status),
        summary: summary ?? meta.summary,
      }
    }
    return {
      state: next,
      gap: seq.gap,
      newEpoch: seq.newEpoch,
      summary: summary ?? { status: span.status },
      kind: 'turn',
    }
  }

  if (msg.phase === 'start') {
    next.openSpans = mergeOpenSpans(next.openSpans, [{ ...span, status: span.status ?? 'running' }])
  } else {
    // end：移出 open 表并合并进 spans
    next.openSpans = next.openSpans.filter((s) => spanKey(s) !== spanKey(span))
    next.spans = mergeSpans(next.spans, [span])
  }
  return { state: next, gap: seq.gap, newEpoch: seq.newEpoch, kind: span.kind }
}

/** 合并 HTTP 历史 trace（去重合并，不覆盖已有 timeline / 选中态）。 */
export function mergeHistoryTrace(
  state: InspectorState,
  turns: {
    turn_id: string
    turn?: number
    started_at_us: number
    ended_at_us?: number
    status?: string
    complete?: boolean
    ongoing?: boolean
    legacy?: boolean
    truncated?: boolean
    dropped_spans?: number
    summary?: TurnSummary
    spans?: InspectorSpan[]
  }[],
  opts: { captureEnabled?: boolean; available?: boolean; scanTruncated?: boolean } = {},
): InspectorState {
  const next: InspectorState = { ...state }
  if (opts.captureEnabled !== undefined) next.captureEnabled = opts.captureEnabled
  if (opts.available !== undefined) next.available = opts.available
  if (opts.scanTruncated !== undefined) next.scanTruncated = opts.scanTruncated
  if (turns.length === 0) return next

  // 优先当前回合；但实时进行中的回合可能尚未落盘（HTTP 只能返回旧回合），
  // 这种情况下必须保留实时回合，不能用旧回合覆盖当前 turnMeta/spans。
  const liveTurn =
    state.turnMeta && state.turnMeta.ongoing && !state.turnMeta.complete
      ? state.turnMeta
      : null
  const matching = liveTurn
    ? turns.find((t) => t.turn_id === liveTurn.turnId)
    : undefined
  if (liveTurn && !matching) {
    // 合并 HTTP 里已有的其他回合 span，但保持当前实时回合元数据不变
    next.spans = mergeSpans(
      state.spans,
      turns.flatMap((t) => t.spans ?? []),
    )
    return next
  }
  const current =
    matching ??
    turns.find((t) => t.turn_id === state.turnId) ??
    turns.find((t) => t.ongoing) ??
    turns[0]
  const meta = turnTraceToMeta(current)
  const prev = state.turnMeta
  const merged: TurnMeta =
    prev && prev.turnId === meta.turnId
      ? {
          ...meta,
          // 保留实时侧已知的更权威信息
          ongoing: meta.ongoing || (prev.ongoing && !meta.complete),
          summary: meta.summary ?? prev.summary,
        }
      : meta
  next.turnMeta = merged
  next.turnId = merged.turnId
  next.spans = mergeSpans(state.spans, current.spans ?? [])
  return next
}

// ---------- 筛选 / 搜索 ----------

export type InspectorFilter = 'all' | 'tool' | 'failed' | 'slow'

/** 慢工具阈值：>1s（明确排除 LLM）。 */
export const SLOW_TOOL_MS = 1000

export const FILTER_LABELS: Record<InspectorFilter, string> = {
  all: '全部',
  tool: '工具',
  failed: '失败',
  slow: '慢工具 >1s',
}

export function matchesFilter(row: InspectorRow, filter: InspectorFilter): boolean {
  switch (filter) {
    case 'tool':
      return row.kind === 'tool' || row.kind === 'mcp'
    case 'failed':
      return row.status === 'error'
    case 'slow':
      return row.kind !== 'llm' && row.durationMs >= SLOW_TOOL_MS
    default:
      return true
  }
}

/** 搜索：`name` / `target` / `call_id` / `args` 大小写不敏感包含。 */
export function matchesQuery(row: InspectorRow, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  return [row.name, row.target, row.callId ?? '', row.args ?? ''].some((v) =>
    v.toLowerCase().includes(q),
  )
}

export function filterInspectorRows(
  rows: InspectorRow[],
  filter: InspectorFilter,
  query: string,
): InspectorRow[] {
  return rows.filter((r) => matchesFilter(r, filter) && matchesQuery(r, query))
}

/** 各筛选的计数（统计条 / 筛选 chip 用）。 */
export function filterCounts(rows: InspectorRow[]): Record<InspectorFilter, number> {
  return {
    all: rows.length,
    tool: rows.filter((r) => matchesFilter(r, 'tool')).length,
    failed: rows.filter((r) => matchesFilter(r, 'failed')).length,
    slow: rows.filter((r) => matchesFilter(r, 'slow')).length,
  }
}

/** 行耗时文案（列表列）。 */
export function rowDurationLabel(row: InspectorRow): string {
  return formatRowMs(row.durationMs)
}

/** 阶段条宽度百分比（详情面板）。 */
export function phaseWidthPct(phase: { ms: number }, phases: { ms: number }[]): number {
  const max = Math.max(1, ...phases.map((p) => p.ms))
  return phaseBarPct(phase.ms, max)
}

/** 回合耗时占比（统计条 tooltip）。 */
export function sharePct(partMs: number, totalMs: number): string {
  if (!Number.isFinite(totalMs) || totalMs <= 0) return '0%'
  return formatPct(partMs / totalMs)
}
