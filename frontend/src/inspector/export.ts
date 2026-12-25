/**
 * Inspector 导出（当前回合）。
 *
 * - JSON：结构化导出，保留 turn 元数据、统计、行模型（含参数/结果）、原始 spans 与 live 行；
 * - Markdown：人可读报告，包含统计表、调用列表和逐行参数/结果详情；
 * - 文件名：`majortom-inspector-<session>-turn-<N>-<UTC时间>.<ext>`（无会话/回合时回退 safe 值）。
 *
 * 纯函数部分（buildInspectorExport / inspectorExportJSON / inspectorExportMarkdown /
 * exportFilename）不依赖 DOM，可在现有 vitest Node 环境直接测试。
 */
import { formatMs, formatOffsetMs, formatRowMs } from './format'
import { t } from '../i18n'
import type {
  InspectorModel,
  InspectorRow,
  InspectorSpan,
  InspectorState,
  InspectorStats,
  LiveRow,
  TurnMeta,
} from './types'

export interface InspectorExportData {
  format: 'majortom.inspector.export'
  version: 1
  exported_at: string
  session_id: string
  capture_enabled: boolean
  available: boolean
  scan_truncated: boolean
  legacy: boolean
  truncated: boolean
  turn: TurnMeta | null
  stats: InspectorStats
  rows: InspectorRow[]
  spans: InspectorSpan[]
  open_spans: InspectorSpan[]
  live: LiveRow[]
}

export interface BuildExportOptions {
  sessionId: string
  state: InspectorState
  model: InspectorModel
  now?: Date
}

const TURN_STATUS: Record<string, string> = {
  ok: '成功',
  error: '失败',
  cancelled: '已中断',
  unknown: '未知',
}

const ROW_STATUS: Record<InspectorRow['status'], string> = {
  ok: '成功',
  error: '失败',
  running: '进行中',
  cancelled: '已中断',
}

const KIND_LABELS: Record<InspectorRow['kind'], string> = {
  llm: 'LLM',
  tool: '工具',
  approval: '审批',
  mcp: 'MCP',
}

function inCurrentTurn<T extends { turn_id?: string }>(items: T[], turnId: string): T[] {
  if (!turnId) return items
  return items.filter((item) => !item.turn_id || item.turn_id === turnId)
}

/** 构建当前回合的导出数据（纯函数）。 */
export function buildInspectorExport({
  sessionId,
  state,
  model,
  now = new Date(),
}: BuildExportOptions): InspectorExportData {
  const turnId = state.turnMeta?.turnId ?? state.turnId
  const spans = inCurrentTurn(state.spans, turnId)
  const openSpans = inCurrentTurn(state.openSpans, turnId)
  const live = turnId ? state.live.filter((row) => row.turnId === turnId) : state.live
  return {
    format: 'majortom.inspector.export',
    version: 1,
    exported_at: now.toISOString(),
    session_id: sessionId,
    capture_enabled: state.captureEnabled,
    available: state.available,
    scan_truncated: state.scanTruncated,
    legacy: model.legacy,
    truncated: model.truncated,
    turn: state.turnMeta,
    stats: model.stats,
    rows: model.rows,
    spans,
    open_spans: openSpans,
    live,
  }
}

/** JSON 文本（2 空格缩进 + 结尾换行）。 */
export function inspectorExportJSON(data: InspectorExportData): string {
  return JSON.stringify(data, null, 2) + '\n'
}

function inlineText(value: unknown): string {
  return String(value ?? '')
    .replace(/\s+/g, ' ')
    .replace(/\|/g, '\\|')
    .trim()
}

function formatStartUs(us: number | undefined): string {
  if (us === undefined || !Number.isFinite(us) || us <= 0) return '—'
  const date = new Date(us / 1000)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toISOString()
}

function turnStatusLabel(turn: TurnMeta): string {
  if (turn.ongoing && !turn.complete) return t('进行中')
  return t(TURN_STATUS[turn.status] ?? turn.status)
}

function looksJson(text: string): boolean {
  const trimmed = text.trim()
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return false
  try {
    const parsed: unknown = JSON.parse(trimmed)
    return parsed !== null && typeof parsed === 'object'
  } catch {
    return false
  }
}

function codeBlock(text: string, lang: string): string {
  let longest = 0
  for (const match of text.matchAll(/`+/g)) {
    longest = Math.max(longest, match[0].length)
  }
  const fence = '`'.repeat(Math.max(3, longest + 1))
  const body = text.endsWith('\n') ? text : text + '\n'
  return `${fence}${lang}\n${body}${fence}`
}

/** Markdown 报告（当前回合）。 */
export function inspectorExportMarkdown(data: InspectorExportData): string {
  const lines: string[] = []
  lines.push(`# ${t('majortom Inspector 导出')}`, '')
  lines.push(`- ${t('会话：')}\`${inlineText(data.session_id || '—')}\``)
  if (data.turn) {
    const turnLabel = data.turn.turn !== undefined ? `Turn ${data.turn.turn}` : t('当前回合')
    lines.push(`- ${t('回合：')}${turnLabel} (\`${inlineText(data.turn.turnId)}\`)`)
    lines.push(`- ${t('状态：')}${turnStatusLabel(data.turn)}`)
    lines.push(`- ${t('开始：')}${formatStartUs(data.turn.startedAtUs)}`)
    if (data.turn.endedAtUs !== undefined && data.turn.endedAtUs >= data.turn.startedAtUs) {
      lines.push(`- ${t('结束：')}${formatStartUs(data.turn.endedAtUs)}`)
    }
  } else {
    lines.push(`- ${t('回合：')}${t('无')}`)
  }
  lines.push(`- ${t('总耗时')}：${formatMs(data.stats.totalMs)}`)
  lines.push(`- ${t('导出时间：')}${data.exported_at}`)
  if (data.legacy) lines.push(`- ${t('注意：旧格式 trace（已做兼容归一化）')}`)
  if (data.truncated) {
    const dropped = data.turn?.droppedSpans
    lines.push(`- ${t('注意：数据已截断（丢弃 {n} 条）', { n: dropped !== undefined ? dropped : '—' })}`)
  }
  if (data.scan_truncated) lines.push(`- ${t('注意：会话扫描已截断')}`)

  lines.push('', `## ${t('统计')}`, '', `| ${t('指标')} | ${t('值')} |`, '| --- | --- |')
  lines.push(`| ${t('总耗时')} | ${formatMs(data.stats.totalMs)} |`)
  lines.push(`| LLM | ${formatMs(data.stats.llmMs)} |`)
  lines.push(`| ${t('工具 / MCP')} | ${formatMs(data.stats.toolMs)} |`)
  lines.push(`| ${t('审批等待')} | ${formatMs(data.stats.approvalMs)} |`)
  lines.push(`| ${t('失败')} | ${data.stats.failed} |`)
  lines.push(`| ${t('峰值并发')} | ${data.stats.peakConcurrency} |`)

  lines.push('', `## ${t('调用列表')}`, '')
  if (data.rows.length === 0) {
    lines.push(`_${t('暂无调用记录')}_`)
  } else {
    lines.push(
      `| # | ${t('类型')} | ${t('名称')} | ${t('目标')} | ${t('状态')} | ${t('耗时')} | ${t('开始')} | ${t('大小')} | ${t('步骤')} |`,
      '| --- | --- | --- | --- | --- | --- | --- | --- | --- |',
    )
    data.rows.forEach((row, index) => {
      const phases = row.phases.length
        ? row.phases.map((p) => `${p.label} ${formatMs(p.ms)}`).join(' / ')
        : '—'
      lines.push(
        `| ${index + 1} | ${t(KIND_LABELS[row.kind] ?? row.kind)} | ${inlineText(row.name)} | ${inlineText(row.target)} | ${t(ROW_STATUS[row.status] ?? row.status)} | ${formatRowMs(row.durationMs)} | ${formatOffsetMs(row.startMs)} | ${inlineText(row.sizeLabel || '—')} | ${inlineText(phases)} |`,
      )
    })
  }

  if (data.rows.length > 0) {
    lines.push('', `## ${t('详情')}`)
    data.rows.forEach((row, index) => {
      const headingTarget = row.target ? ` — ${inlineText(row.target)}` : ''
      lines.push('', `### ${index + 1}. ${inlineText(row.name)}${headingTarget}`, '')
      lines.push(`- ${t('类型')}：${t(KIND_LABELS[row.kind] ?? row.kind)}`)
      lines.push(`- ${t('状态')}：${t(ROW_STATUS[row.status] ?? row.status)}${row.provisional ? t('（实时临时行）') : ''}`)
      lines.push(`- ${t('耗时')}：${formatMs(row.durationMs)}（${t('开始')} ${formatOffsetMs(row.startMs)}）`)
      if (row.sizeLabel) lines.push(`- ${t('大小 / 用量')}：${inlineText(row.sizeLabel)}`)
      if (row.callId) lines.push(`- Call ID：\`${inlineText(row.callId)}\``)
      if (row.phases.length > 0) {
        lines.push(
          `- ${t('步骤')}：${row.phases.map((p) => `${inlineText(p.label)} ${formatMs(p.ms)}`).join(' · ')}`,
        )
      }
      if (row.tokens) {
        const parts: string[] = []
        if (row.tokens.prompt !== undefined) parts.push(`prompt ${row.tokens.prompt}`)
        if (row.tokens.completion !== undefined) parts.push(`completion ${row.tokens.completion}`)
        if (row.tokens.cached !== undefined) parts.push(`cached ${row.tokens.cached}`)
        if (parts.length > 0) lines.push(`- Tokens：${parts.join(' · ')}`)
      }
      lines.push('', `**${t('参数')}**`, '')
      if (row.args) lines.push(codeBlock(row.args, looksJson(row.args) ? 'json' : 'text'))
      else lines.push(`_${t('未记录')}_`)
      lines.push('', `**${t('结果')}**`, '')
      if (row.content !== undefined && row.content !== '') {
        lines.push(codeBlock(row.content, looksJson(row.content) ? 'json' : 'text'))
      } else {
        lines.push(`_${t('未记录')}_`)
      }
    })
  }

  return lines.join('\n') + '\n'
}

/** 导出文件名；UTF 时间戳便于排序且不含路径分隔符。 */
export function exportFilename(
  sessionId: string,
  turn: number | undefined,
  ext: 'json' | 'md',
  now: Date = new Date(),
): string {
  const safeSession = (sessionId || 'session')
    .replace(/[^a-zA-Z0-9._-]+/g, '_')
    .replace(/^_+|_+$/g, '')
    .slice(0, 48) || 'session'
  const turnPart = turn !== undefined ? `turn-${turn}` : 'current'
  const stamp = now
    .toISOString()
    .replace(/[-:]/g, '')
    .replace(/\.\d{3}Z$/, 'Z')
  return `majortom-inspector-${safeSession}-${turnPart}-${stamp}.${ext}`
}

/** 浏览器下载文本文件（SSR / 测试环境无 DOM 时安全跳过）。 */
export function downloadTextFile(filename: string, content: string, mimeType: string): void {
  if (
    typeof document === 'undefined' ||
    typeof Blob === 'undefined' ||
    typeof URL === 'undefined' ||
    typeof URL.createObjectURL !== 'function'
  ) {
    return
  }
  const blob = new Blob([content], { type: mimeType })
  const url = URL.createObjectURL(blob)
  try {
    const link = document.createElement('a')
    link.href = url
    link.download = filename
    link.rel = 'noopener'
    link.style.display = 'none'
    document.body.appendChild(link)
    link.click()
    link.remove()
  } finally {
    window.setTimeout(() => URL.revokeObjectURL(url), 0)
  }
}
