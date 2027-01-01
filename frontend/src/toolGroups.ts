/**
 * 工具轨迹分组 —— 把消息流里连续的工具调用收成一组（纯函数，便于单测）。
 *
 * 实时事件和历史回放都往 timeline 里追加 `tool` 条目；渲染前用
 * `groupTimeline` 把相邻的 `tool` 合成一个「工作轨迹」节点，
 * 其余条目原样保留，顺序不变。
 */
import type { Item, ToolItem } from './types'
import { describeResult, summarizeToolArgs } from './toolFormat'

export type PlainItem = Extract<Item, { kind: 'user' | 'assistant' | 'thinking' | 'notice' }>

export type TimelineNode =
  | { type: 'item'; key: string; item: PlainItem }
  | { type: 'tools'; key: string; tools: ToolItem[] }

/** 相邻的 `tool` 条目合并成一组；返回的 key 取组内第一条的 id，便于 React 稳定复用。 */
export function groupTimeline(items: Item[]): TimelineNode[] {
  const nodes: TimelineNode[] = []
  let run: ToolItem[] = []
  const flush = () => {
    if (run.length === 0) return
    nodes.push({ type: 'tools', key: `tools:${run[0].id}`, tools: run })
    run = []
  }
  for (const item of items) {
    if (item.kind === 'tool') {
      run.push(item)
      continue
    }
    flush()
    nodes.push({ type: 'item', key: item.id, item })
  }
  flush()
  return nodes
}

export interface ToolGroupStats {
  total: number
  completed: number
  failed: number
  running: boolean
  /** 当前运行步骤是组内第几步（1 起）；没有运行步骤时为 -1 */
  runningIndex: number
  /** 各工具出现次数，按首次出现顺序 */
  counts: { name: string; count: number }[]
  /** 第一条开始到最后一轮结束的耗时（毫秒）；缺时间戳时为 null */
  durationMs: number | null
}

export function summarizeTools(tools: ToolItem[]): ToolGroupStats {
  let completed = 0
  let failed = 0
  let runningIndex = -1
  let earliest = Infinity
  let latest = -Infinity
  const order: string[] = []
  const counts = new Map<string, number>()
  tools.forEach((tool, i) => {
    const name = tool.name || 'tool'
    if (!counts.has(name)) order.push(name)
    counts.set(name, (counts.get(name) || 0) + 1)
    if (tool.status === 'completed') completed++
    else if (tool.status === 'failed') failed++
    else if (tool.status === 'running' && runningIndex < 0) runningIndex = i + 1
    if (tool.startedAt !== undefined) earliest = Math.min(earliest, tool.startedAt)
    if (tool.endedAt !== undefined) latest = Math.max(latest, tool.endedAt)
  })
  const durationMs =
    earliest !== Infinity && latest !== -Infinity && latest >= earliest ? latest - earliest : null
  return {
    total: tools.length,
    completed,
    failed,
    running: runningIndex >= 0,
    runningIndex,
    counts: order.map((name) => ({ name, count: counts.get(name) || 0 })),
    durationMs,
  }
}

/** 轨迹组头的耗时文案：8.4s / 32s / 1m 32s。 */
export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return ''
  if (ms < 10000) return `${(ms / 1000).toFixed(1)}s`
  const sec = Math.round(ms / 1000)
  if (sec < 60) return `${sec}s`
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return s === 0 ? `${m}m` : `${m}m ${s}s`
}

/** 执行中的累计耗时：整秒递增（3s / 1m 5s），配合每秒刷新显示。 */
export function formatElapsed(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return ''
  const sec = Math.floor(ms / 1000)
  if (sec < 60) return `${sec}s`
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return s === 0 ? `${m}m` : `${m}m ${s}s`
}

export interface ToolStepParts {
  /** 主要对象：命令 / 路径 / 关键词 */
  target: string
  /** 次要信息：目录、行号、结果体积…… */
  meta: string
  /** target 是文件路径还是目录（决定显示文件 / 文件夹图标）；命令、关键词等不标记 */
  targetKind?: 'file' | 'dir'
}

const FILE_TARGET_TOOLS = new Set(['read', 'read_file', 'write', 'write_file', 'edit', 'edit_file'])
const DIR_TARGET_TOOLS = new Set(['list_directory', 'ls'])

const canonicalName = (name: string) => name.trim().toLowerCase()

function oneLine(text: string): string {
  return text.replace(/\s+/g, ' ').trim()
}

/** 服务端 summary 形如 `Read(file_path=a.go)`：去掉工具名前缀，只留参数部分。 */
function stripSummaryPrefix(summary: string, name: string): string {
  const text = summary.trim()
  const prefix = `${name}(`
  if (name && text.toLowerCase().startsWith(prefix.toLowerCase()) && text.endsWith(')')) {
    return text.slice(prefix.length, -1)
  }
  return text
}

/** 轨道里单行步骤的「工具名 + 主要参数 + 次要信息」。 */
export function describeToolStep(
  name: string,
  args?: string,
  summary?: string,
  content?: string,
): ToolStepParts {
  const parsed = args ? summarizeToolArgs(name, args) : null
  let target = ''
  const extras: string[] = []
  if (parsed?.command) {
    target = oneLine(parsed.command)
    for (const item of parsed.items) extras.push(oneLine(item.value))
  } else if (parsed?.primary) {
    target = oneLine(parsed.primary.value)
    for (const item of parsed.items) extras.push(oneLine(item.value))
  } else if (summary && summary.trim() !== '') {
    target = oneLine(stripSummaryPrefix(summary, name))
  }
  if (content) extras.push(describeResult(content))
  const canonical = canonicalName(name)
  const targetKind = target
    ? FILE_TARGET_TOOLS.has(canonical)
      ? 'file'
      : DIR_TARGET_TOOLS.has(canonical)
        ? 'dir'
        : undefined
    : undefined
  return { target, meta: extras.filter(Boolean).join(' · '), targetKind }
}
