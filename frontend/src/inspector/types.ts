/**
 * Inspector（工具调用检查器）的共享类型。
 *
 * 与后端契约一一对应（见 docs/internals/inspector.md §4.1 / §4.3）：
 * - `InspectorSpan` 直接复用 `telemetry.Event` 的 JSON 字段（v2 带 schema / turn_id）；
 * - `SessionTrace` / `TurnTrace` 是 `GET /api/sessions/:id/traces` 的响应结构。
 */

/** 停靠位置：只支持右侧（与工作区文件面板一致）。 */
export type Dock = 'right'

/** `TurnTrace.status`：文件事实或 `unknown`（不完整回合）。 */
export type TurnStatus = 'ok' | 'error' | 'cancelled' | 'unknown'

/** 顶层行状态：`ongoing` 覆盖 `unknown` 显示为 running。 */
export type RowStatus = 'ok' | 'error' | 'running' | 'cancelled'

export type SpanKind =
  | 'llm' | 'tool' | 'approval' | 'mcp' | 'tool_exec' | 'policy' | 'storage' | 'turn' | 'compaction'

export interface InspectorSpan {
  schema?: number
  ts_us: number
  kind: SpanKind
  name?: string
  session?: string
  turn_id?: string
  turn?: number
  call_id?: string
  dur_us?: number
  first_us?: number
  pre_us?: number
  status?: string
  bytes?: number
  in_tokens?: number
  out_tokens?: number
  cached_tokens?: number
  attrs?: Record<string, unknown>
  summary?: TurnSummary
}

/** `telemetry.TurnSummary` 的 JSON 形态（只列 Inspector 用到的字段）。 */
export interface TurnSummary {
  turn?: number
  session?: string
  model?: string
  wall_us?: number
  status?: string
  iterations?: number
  llm_us?: number
  llm_first_us?: number
  prompt_tokens?: number
  completion_tokens?: number
  cached_tokens?: number
  tool_calls?: number
  tool_errors?: number
  tool_total_us?: number
  tool_exec_us?: number
  tool_pre_exec_us?: number
  tool_max_concurrent?: number
  approval_count?: number
  approval_us?: number
  policy_count?: number
  policy_us?: number
  mcp_us?: number
  storage_ops?: number
  storage_us?: number
  question_wait_us?: number
}

export interface TurnTrace {
  turn_id: string
  turn?: number
  started_at_us: number
  ended_at_us?: number
  status?: TurnStatus | string
  complete?: boolean
  ongoing?: boolean
  legacy?: boolean
  truncated?: boolean
  dropped_spans?: number
  summary?: TurnSummary
  spans?: InspectorSpan[]
}

export interface SessionTrace {
  session_id: string
  capture_enabled: boolean
  available: boolean
  scan_truncated?: boolean
  turns: TurnTrace[]
}

/** 回合元数据（前端状态，字段与 §5.2 对齐）。 */
export interface TurnMeta {
  turnId: string
  turn?: number
  startedAtUs: number
  endedAtUs?: number
  status: TurnStatus
  complete: boolean
  ongoing?: boolean
  truncated?: boolean
  droppedSpans?: number
  legacy?: boolean
  summary?: TurnSummary
}

export interface InspectorPhase {
  label: string
  ms: number
  tone: string
}

export interface InspectorRow {
  /** `${turnId}:${kind}:${callId || iteration/ts}`，稳定 key。 */
  id: string
  turnId: string
  /** 所属回合序号（缺失时用 turnId 前 8 位），用于列表按回合区分。 */
  turnLabel: string
  /** 回合配色索引，循环使用 6 种颜色。 */
  turnIndex: number
  kind: 'llm' | 'tool' | 'approval' | 'mcp'
  name: string
  target: string
  targetKind?: 'file' | 'dir'
  startMs: number
  durationMs: number
  sizeLabel: string
  status: RowStatus
  provisional?: boolean
  /** 该工具调用属于后台任务（background_task 或带 run_in_background 的 Bash）。 */
  background?: boolean
  callId?: string
  args?: string
  content?: string
  phases: InspectorPhase[]
  tokens?: { prompt?: number; completion?: number; cached?: number }
  /** 是否已在 trace/历史中看到权威 span（provisional 行为 false）。 */
  authoritative?: boolean
}

export interface InspectorStats {
  totalMs: number
  llmMs: number
  toolMs: number
  approvalMs: number
  failed: number
  peakConcurrency: number
  /** 所有回合累计 token（prompt + completion）；缺失时为 0，界面不显示。 */
  tokens: number
  promptTokens: number
  completionTokens: number
}

export interface InspectorModel {
  rows: InspectorRow[]
  stats: InspectorStats
  timelineTotalMs: number
  truncated: boolean
  legacy: boolean
  /** 模型包含的回合（按 startedAtUs 升序；多回合时用于区分）。 */
  turns?: TurnMeta[]
}

/** 实时行（provisional）：来自 WS 事件而非 trace span。 */
export interface LiveRow {
  turnId: string
  kind: 'llm' | 'tool' | 'approval' | 'mcp'
  /** 工具行用 call_id；LLM 行用 iteration；审批行用 request_id。 */
  key?: string
  iteration?: number
  name?: string
  tsUs: number
  durUs?: number
  status?: string
  args?: string
  content?: string
  bytes?: number
  /** 客户端时间（ms）起算的 provisional 行。 */
  provisional?: boolean
}

/** `trace_subscribed` 的 active_turn 快照。 */
export interface ActiveTurn {
  turn_id: string
  turn?: number
  started_at_us: number
  status?: string
}

/** WS 实时消息（`turn_started` / `trace`）。 */
export interface TraceMessage {
  type: 'trace' | 'turn_started'
  epoch?: string
  seq?: number
  phase?: 'start' | 'end'
  turn_id?: string
  session_id?: string
  turn?: number
  started_at_us?: number
  span?: InspectorSpan
  /** 已解析的 span（`trace` 消息的 span 字段）。 */
  kind?: SpanKind
}

export interface TraceSubscribed {
  type: 'trace_subscribed'
  session_id?: string
  epoch?: string
  active_turn?: ActiveTurn | null
  open_spans?: InspectorSpan[]
}

/** Inspector 数据流状态（useInspector 持有）。 */
export interface InspectorState {
  epoch: string
  lastSeq: number
  needsRefresh: boolean
  turnId: string
  turnMeta: TurnMeta | null
  spans: InspectorSpan[]
  openSpans: InspectorSpan[]
  live: LiveRow[]
  loading: boolean
  error: string | null
  captureEnabled: boolean
  available: boolean
  scanTruncated: boolean
}
