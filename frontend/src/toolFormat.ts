/**
 * 工具调用参数/结果的展示格式化（纯函数）。
 *
 * 移植自 dojo 前端（frontend/src/components/agent/toolFormat.ts），按 majortom
 * 的工具集改写：Read / Write / Edit / Bash / Glob / Grep / question /
 * update_plan / memory / delegate_to_agent / todo / skill / mcp_client /
 * WebFetch / WebSearch / job_* / get_time 以及 `mcp__server__tool` 形式的 MCP 工具。
 *
 * - **通用**：能解析成 JSON 对象/数组的串，统一转成 2 空格缩进并做语法高亮；
 *   非 JSON（Bash 输出、纯文本）保持等宽文本。
 * - **按工具摘要**：高频工具的参数原本是给机器看的 JSON，直接铺给用户没意义；
 *   转成「路径 / 行范围 / 命令」这种可读字段。只要参数里还有没覆盖的嵌套结构，
 *   就退回完整 JSON，保证不丢信息。
 */

import { t } from './i18n'

/** 参数摘要里的一行键值。 */
export interface ToolArgItem {
  label: string
  value: string
}

/** 参数摘要：命令类工具用 command，其余用 primary + items。 */
export interface ToolArgSummary {
  /** Bash 整条命令：单独用代码块展示 */
  command?: string
  /** 主参数（路径 / URL / 关键词），用强调色胶囊 */
  primary?: ToolArgItem
  items: ToolArgItem[]
}

export interface ParsedJson {
  value: unknown
  pretty: string
}

/** 只把「对象/数组」当作 JSON：纯文本 `42`、`"ok"` 不应该被着色。 */
export function parseJsonObjectOrArray(raw: string): ParsedJson | null {
  const trimmed = raw.trim()
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return null
  try {
    const value: unknown = JSON.parse(trimmed)
    if (value === null || typeof value !== 'object') return null
    return { value, pretty: JSON.stringify(value, null, 2) }
  } catch {
    return null
  }
}

export type JsonTokenKind = 'plain' | 'key' | 'string' | 'number' | 'boolean' | 'null'

export interface JsonToken {
  text: string
  kind: JsonTokenKind
}

const JSON_TOKEN =
  /("(?:\\.|[^"\\])*")(\s*:)?|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|\b(?:true|false|null)\b/g

/**
 * 把已经 pretty 的 JSON 文本切成着色 token。
 *
 * 在渲染层拼 React 节点，不用 innerHTML——工具参数/结果里可能是任意用户内容。
 */
export function tokenizeJson(text: string): JsonToken[] {
  const out: JsonToken[] = []
  let last = 0
  for (const match of text.matchAll(JSON_TOKEN)) {
    const index = match.index ?? 0
    if (index > last) out.push({ text: text.slice(last, index), kind: 'plain' })
    const token = match[0]
    let kind: JsonTokenKind
    if (match[1] !== undefined) {
      // 后跟冒号的字符串是键（冒号一并着色，视觉上更整齐）
      kind = match[2] ? 'key' : 'string'
    } else if (token === 'true' || token === 'false') {
      kind = 'boolean'
    } else if (token === 'null') {
      kind = 'null'
    } else {
      kind = 'number'
    }
    out.push({ text: token, kind })
    last = index + token.length
  }
  if (last < text.length) out.push({ text: text.slice(last), kind: 'plain' })
  return out
}

/** 字节数 → 「1.4 KB」。 */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) {
    const kb = bytes / 1024
    return `${kb >= 10 ? kb.toFixed(0) : kb.toFixed(1)} KB`
  }
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

export function countLines(text: string): number {
  if (text === '') return 0
  return text.split('\n').length
}

/** 参数的「N 项」/结果的「JSON · N 条」摘要。 */
export function describeArgs(raw: string): string {
  const parsed = parseJsonObjectOrArray(raw)
  if (!parsed) return formatBytes(raw.length)
  const value = parsed.value
  if (Array.isArray(value)) return t('{n} 项', { n: value.length })
  return t('{n} 项', { n: Object.keys(value as Record<string, unknown>).length })
}

export function describeResult(raw: string): string {
  const parsed = parseJsonObjectOrArray(raw)
  if (parsed) {
    const value = parsed.value
    if (Array.isArray(value)) return t('JSON · {n} 条', { n: value.length })
    return t('JSON · {n} 字段', { n: Object.keys(value as Record<string, unknown>).length })
  }
  const lines = countLines(raw)
  if (lines > 1) return t('{n} 行 · {size}', { n: lines, size: formatBytes(raw.length) })
  return formatBytes(raw.length)
}

/** 工具名统一成小写去匹配（协议里是 Read，历史/小写变体里可能是 read）。 */
function canonicalToolName(name: string): string {
  return name.trim().toLowerCase()
}

function pickString(args: Record<string, unknown>, keys: string[]): string | undefined {
  for (const key of keys) {
    const value = args[key]
    if (typeof value === 'string' && value.trim() !== '') return value
  }
  return undefined
}

function pickNumber(args: Record<string, unknown>, keys: string[]): number | undefined {
  for (const key of keys) {
    const value = args[key]
    if (typeof value === 'number' && Number.isFinite(value)) return value
  }
  return undefined
}

function pickBoolean(args: Record<string, unknown>, keys: string[]): boolean | undefined {
  for (const key of keys) {
    const value = args[key]
    if (typeof value === 'boolean') return value
  }
  return undefined
}

function basename(path: string): string {
  const parts = path.split(/[\\/]/).filter(Boolean)
  return parts[parts.length - 1] ?? path
}

function formatTimeout(ms: number): string {
  if (ms >= 1000) {
    const seconds = ms / 1000
    return t('{n} 秒', { n: Number.isInteger(seconds) ? seconds : seconds.toFixed(1) })
  }
  return t('{n} 毫秒', { n: ms })
}

/** cortex 的 `command` 工具用秒；显式毫秒字段走 formatTimeout。 */
function formatSeconds(seconds: number): string {
  return t('{n} 秒', { n: Number.isInteger(seconds) ? seconds : seconds.toFixed(1) })
}

function usedKeys(args: Record<string, unknown>, keys: string[]): Set<string> {
  const out = new Set<string>()
  for (const key of keys) {
    if (args[key] !== undefined) out.add(key)
  }
  return out
}

function formatList(value: unknown): string {
  if (!Array.isArray(value)) return ''
  const parts = value.filter((v): v is string => typeof v === 'string' && v.trim() !== '')
  return parts.length > 3 ? t('{list} 等 {n} 项', { list: parts.slice(0, 3).join('、'), n: parts.length }) : parts.join('、')
}

/**
 * 把已知工具的参数转成可读摘要；不认识/结构不符返回 null（调用方走 JSON）。
 *
 * 覆盖检查：已知字段之外只要还有对象/数组值，就退回完整 JSON，避免摘要
 * 悄悄吞掉 body / 列表这类结构。
 */
export function summarizeToolArgs(toolName: string, raw: string): ToolArgSummary | null {
  const parsed = parseJsonObjectOrArray(raw)
  if (!parsed || Array.isArray(parsed.value)) return null
  const args = parsed.value as Record<string, unknown>
  const name = canonicalToolName(toolName)

  const build = (covered: string[], summary: ToolArgSummary): ToolArgSummary | null => {
    const used = usedKeys(args, covered)
    for (const [key, value] of Object.entries(args)) {
      if (used.has(key)) continue
      if (value !== null && typeof value === 'object') return null
      if (value === undefined) continue
      summary.items.push({ label: key, value: String(value) })
    }
    return summary
  }

  // MCP 工具：mcp__<server>__<tool>
  if (name.startsWith('mcp__')) {
    const parts = toolName.split('__')
    const target = parts.length >= 3 ? `${parts[1]} / ${parts.slice(2).join('__')}` : toolName
    return { primary: { label: t('MCP 工具'), value: target }, items: [] }
  }

  switch (name) {
    case 'read':
    case 'read_file': {
      const path = pickString(args, ['file_path', 'path', 'file'])
      if (!path) return null
      const summary: ToolArgSummary = { primary: { label: t('路径'), value: path }, items: [] }
      const offset = pickNumber(args, ['offset'])
      const limit = pickNumber(args, ['limit'])
      if (offset !== undefined) summary.items.push({ label: t('起始行'), value: String(offset) })
      if (limit !== undefined) summary.items.push({ label: t('行数'), value: String(limit) })
      return build(['file_path', 'path', 'file', 'offset', 'limit'], summary)
    }

    case 'write':
    case 'write_file': {
      const path = pickString(args, ['file_path', 'path', 'file'])
      if (!path) return null
      const summary: ToolArgSummary = { primary: { label: t('路径'), value: path }, items: [] }
      const content = pickString(args, ['content'])
      if (content !== undefined) {
        summary.items.push({
          label: t('内容'),
          value: t('{n} 行 · {size}', { n: countLines(content), size: formatBytes(content.length) }),
        })
      }
      return build(['file_path', 'path', 'file', 'content'], summary)
    }

    case 'edit':
    case 'edit_file': {
      const path = pickString(args, ['file_path', 'path', 'file'])
      if (!path) return null
      const summary: ToolArgSummary = { primary: { label: t('路径'), value: path }, items: [] }
      const from = pickString(args, ['old_string', 'old_text', 'old_str'])
      const to = pickString(args, ['new_string', 'new_text', 'new_str'])
      if (from !== undefined || to !== undefined) {
        summary.items.push({
          label: t('替换'),
          value: t('{from} 行 → {to} 行', {
            from: from === undefined ? '?' : countLines(from),
            to: to === undefined ? '?' : countLines(to),
          }),
        })
      }
      if (Array.isArray(args.hunks)) {
        summary.items.push({ label: t('多块'), value: String(args.hunks.length) })
      }
      if (pickBoolean(args, ['replace_all']) === true) {
        summary.items.push({ label: t('范围'), value: t('全部匹配') })
      }
      return build(
        [
          'file_path', 'path', 'file',
          'old_string', 'old_text', 'old_str',
          'new_string', 'new_text', 'new_str',
          'replace_all', 'hunks',
        ],
        summary,
      )
    }

    case 'bash':
    case 'shell':
    case 'command':
    case 'execute_command': {
      const command = pickString(args, ['command', 'cmd'])
      if (!command) return null
      const summary: ToolArgSummary = { command, items: [] }
      const cwd = pickString(args, ['cwd', 'workdir', 'working_directory'])
      if (cwd !== undefined) summary.items.push({ label: t('目录'), value: cwd })
      // cortex 的 command.timeout 是秒；dojo 风格的 timeout_ms 是毫秒。
      const timeoutMs = pickNumber(args, ['timeout_ms'])
      if (timeoutMs !== undefined) summary.items.push({ label: t('超时'), value: formatTimeout(timeoutMs) })
      else {
        const timeout = pickNumber(args, ['timeout'])
        if (timeout !== undefined) summary.items.push({ label: t('超时'), value: formatSeconds(timeout) })
      }
      if (pickBoolean(args, ['background']) === true) summary.items.push({ label: t('后台'), value: t('是') })
      const description = pickString(args, ['description'])
      if (description !== undefined) summary.items.push({ label: t('说明'), value: description })
      return build(['command', 'cmd', 'cwd', 'workdir', 'working_directory', 'timeout', 'timeout_ms', 'background', 'description'], summary)
    }

    case 'glob': {
      const pattern = pickString(args, ['pattern', 'glob'])
      if (!pattern) return null
      const summary: ToolArgSummary = { primary: { label: t('模式'), value: pattern }, items: [] }
      const path = pickString(args, ['path', 'dir', 'directory'])
      if (path !== undefined) summary.items.push({ label: t('目录'), value: path })
      return build(['pattern', 'glob', 'path', 'dir', 'directory'], summary)
    }

    case 'grep': {
      const pattern = pickString(args, ['pattern', 'query'])
      if (!pattern) return null
      const summary: ToolArgSummary = { primary: { label: t('关键词'), value: pattern }, items: [] }
      const path = pickString(args, ['path', 'dir', 'directory'])
      if (path !== undefined) summary.items.push({ label: t('目录'), value: path })
      const include = pickString(args, ['glob', 'Glob', 'include', 'type'])
      if (include !== undefined) summary.items.push({ label: t('包含'), value: include })
      const mode = pickString(args, ['output_mode'])
      if (mode !== undefined) summary.items.push({ label: t('输出'), value: mode })
      const caseInsensitive = pickBoolean(args, ['-i', 'case_insensitive'])
      if (caseInsensitive === true) summary.items.push({ label: t('选项'), value: t('忽略大小写') })
      return build(
        ['pattern', 'query', 'path', 'dir', 'directory', 'glob', 'Glob', 'include', 'type', 'output_mode', '-i', 'case_insensitive'],
        summary,
      )
    }

    case 'list_directory':
    case 'ls': {
      const path = pickString(args, ['path', 'dir', 'directory']) ?? '.'
      return { primary: { label: t('目录'), value: path }, items: [] }
    }

    case 'question': {
      // 结构化问题：显示第一问的可读文本 + 其余题目数量；隐藏完整题目 JSON。
      const list = Array.isArray(args.questions) ? args.questions : []
      const first = list[0] as Record<string, unknown> | undefined
      const text =
        (first && pickString(first, ['question', 'header'])) || pickString(args, ['question']) || ''
      if (!text) return null
      const summary: ToolArgSummary = { primary: { label: t('提问'), value: text }, items: [] }
      if (list.length > 1) summary.items.push({ label: t('题目'), value: t('{n} 个', { n: list.length }) })
      return summary
    }

    case 'update_plan': {
      const goal = pickString(args, ['goal'])
      if (!goal) return null
      const summary: ToolArgSummary = { primary: { label: t('目标'), value: goal }, items: [] }
      const status = pickString(args, ['status'])
      if (status !== undefined) summary.items.push({ label: t('状态'), value: status })
      if (Array.isArray(args.steps)) summary.items.push({ label: t('步骤'), value: t('{n} 步', { n: args.steps.length }) })
      const budget = pickNumber(args, ['budget_steps'])
      if (budget !== undefined && budget > 0) summary.items.push({ label: t('预算'), value: String(budget) })
      return build(['goal', 'status', 'steps', 'constraints', 'risks', 'verification', 'budget_steps'], summary)
    }

    case 'schedule_task': {
      const action = pickString(args, ['action']) ?? 'create'
      const summary: ToolArgSummary = { primary: { label: t('操作'), value: action }, items: [] }
      const name = pickString(args, ['name'])
      if (name !== undefined) summary.items.push({ label: t('名称'), value: name })
      const type = pickString(args, ['type'])
      if (type !== undefined) summary.items.push({ label: t('类型'), value: type })
      const schedule = pickString(args, ['schedule'])
      if (schedule !== undefined) summary.items.push({ label: t('调度'), value: schedule })
      return build(['action', 'name', 'type', 'schedule', 'enabled', 'timeout_seconds', 'config'], summary)
    }

    case 'memory': {
      const action = pickString(args, ['action']) ?? 'search'
      const summary: ToolArgSummary = { primary: { label: t('操作'), value: action }, items: [] }
      const query = pickString(args, ['query', 'name', 'key', 'category', 'kind'])
      if (query !== undefined) summary.items.push({ label: t('关键词'), value: query })
      return build(
        ['action', 'query', 'kind', 'name', 'title', 'applies_to', 'content', 'category', 'key', 'value', 'limit'],
        summary,
      )
    }

    case 'delegate_to_agent': {
      const action = pickString(args, ['action']) ?? 'run'
      const task = pickString(args, ['task'])
      const primaryValue = task ?? action
      const summary: ToolArgSummary = { primary: { label: t('子代理'), value: primaryValue }, items: [] }
      if (task !== undefined && action !== 'run') summary.items.push({ label: t('操作'), value: action })
      const taskName = pickString(args, ['task_name'])
      if (taskName !== undefined) summary.items.push({ label: t('名称'), value: taskName })
      return build(['action', 'agent', 'task', 'task_name', 'task_id', 'prompt', 'model'], summary)
    }

    case 'todo': {
      const operation = pickString(args, ['operation']) ?? 'list'
      const summary: ToolArgSummary = { primary: { label: t('操作'), value: operation }, items: [] }
      const content = pickString(args, ['content', 'task_id'])
      if (content !== undefined) summary.items.push({ label: t('任务'), value: content })
      return build(['operation', 'task_id', 'content', 'active_form', 'state', 'status'], summary)
    }

    case 'skill': {
      const skill = pickString(args, ['skill_name', 'name', 'skill'])
      if (!skill) return null
      const summary: ToolArgSummary = { primary: { label: t('技能'), value: skill }, items: [] }
      return build(['skill_name', 'name', 'skill', 'input'], summary)
    }

    case 'web_search':
    case 'websearch': {
      const query = pickString(args, ['query', 'q'])
      if (!query) return null
      const summary: ToolArgSummary = { primary: { label: t('关键词'), value: query }, items: [] }
      const limit = pickNumber(args, ['num_results', 'limit', 'max_results', 'count'])
      if (limit !== undefined) summary.items.push({ label: t('条数'), value: String(limit) })
      return build(['query', 'q', 'num_results', 'limit', 'max_results', 'count', 'allowed_domains', 'blocked_domains', 'livecrawl', 'type', 'context_max_characters'], summary)
    }

    case 'web_fetch':
    case 'webfetch': {
      const url = pickString(args, ['url', 'href'])
      if (!url) return null
      const summary: ToolArgSummary = { primary: { label: t('地址'), value: url }, items: [] }
      const format = pickString(args, ['format'])
      if (format !== undefined) summary.items.push({ label: t('格式'), value: format })
      const prompt = pickString(args, ['prompt'])
      if (prompt !== undefined) summary.items.push({ label: t('提示'), value: prompt })
      return build(['url', 'href', 'format', 'prompt', 'timeout'], summary)
    }

    case 'mcp_client': {
      const action = pickString(args, ['action']) ?? 'list_tools'
      const target = pickString(args, ['server_url', 'tool_name']) ?? ''
      const summary: ToolArgSummary = {
        primary: { label: 'MCP', value: `${action}${target ? ' ' + target : ''}`.trim() },
        items: [],
      }
      return summary
    }

    case 'job_output':
    case 'job_kill': {
      const shellId = pickString(args, ['shell_id', 'job_id', 'task_id'])
      if (!shellId) return null
      return { primary: { label: t('后台任务'), value: shellId }, items: [] }
    }

    case 'get_time': {
      const timezone = pickString(args, ['timezone'])
      return { primary: { label: t('时区'), value: timezone ?? t('默认') }, items: [] }
    }

    default:
      return null
  }
}

/** 折叠状态下工具卡头部的短摘要（不展开也能看出在做什么）。 */
export function toolHeadline(toolName: string, raw: string | undefined): string {
  if (!raw) return ''
  const summary = summarizeToolArgs(toolName, raw)
  if (!summary) return ''
  if (summary.command) {
    const firstLine = summary.command.split('\n')[0]
    return firstLine.length > 48 ? `${firstLine.slice(0, 48)}…` : firstLine
  }
  if (!summary.primary) return ''
  const value = summary.primary.value
  const shown = value.includes('/') || value.includes('\\') ? basename(value) : value
  return shown.length > 48 ? `${shown.slice(0, 48)}…` : shown
}

/** mastortom 的 tool_call 事件同时带一眼可读的 summary（如 `Read(file_path=…)`），优先用它。 */
export function headlineOf(toolName: string, args: string | undefined, summary: string | undefined): string {
  if (summary && summary.trim() !== '') return summary
  return toolHeadline(toolName, args)
}

/** 结果文本里明显是错误/失败的行——用于标红，不影响复制内容。 */
const ERROR_LINE =
  /(^|\s)(error|failed|failure|panic|fatal|traceback)\b|exit code [1-9]\d*|\berror:/i

export function isErrorLine(line: string): boolean {
  return ERROR_LINE.test(line)
}

export { formatList }
