/**
 * 文件预览类型判定与解析工具。
 *
 * 移植自 dinotty 的 `previewFileKind` / `csvPreview` / `ipynb` / `structuredOutline`，
 * 去掉 Vue 与编辑器相关依赖，只保留「给定文件名 + 文本内容 → 该怎么渲染」的部分。
 *
 * 所有函数都是纯函数（不碰 DOM），方便单测。
 */

/** 预览大类。 */
export type PreviewKind =
  | 'markdown'
  | 'json'
  | 'yaml'
  | 'csv'
  | 'ipynb'
  | 'log'
  | 'svg'
  | 'html'
  | 'image'
  | 'pdf'
  | 'text'

const IMAGE_RE = /\.(png|jpe?g|gif|webp|bmp|ico|avif)$/i

/** 按文件名推断预览类型（不含内容嗅探）。 */
export function previewKindFor(name: string): PreviewKind {
  const base = (name.split(/[\\/]/).pop() ?? '').toLowerCase()
  if (/\.(md|mdx|markdown)$/.test(base)) return 'markdown'
  if (base.endsWith('.json') || base.endsWith('.jsonc') || base.endsWith('.geojson')) return 'json'
  if (/\.(ya?ml)$/.test(base) || base.endsWith('.toml')) return 'yaml'
  if (base.endsWith('.csv') || base.endsWith('.tsv')) return 'csv'
  if (base.endsWith('.ipynb')) return 'ipynb'
  if (base.endsWith('.log')) return 'log'
  if (base.endsWith('.svg')) return 'svg'
  if (base.endsWith('.html') || base.endsWith('.htm')) return 'html'
  if (base.endsWith('.pdf')) return 'pdf'
  if (IMAGE_RE.test(base)) return 'image'
  return 'text'
}

/** 拆出 Markdown 的 frontmatter（`---` 包起来的头部）与正文。 */
export function splitFrontmatter(src: string): { meta: [string, string][]; body: string } {
  const m = src.match(/^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/)
  if (!m) return { meta: [], body: src }
  const meta: [string, string][] = []
  for (const line of m[1].split(/\r?\n/)) {
    const kv = line.match(/^([A-Za-z0-9_.-]+)\s*:\s*(.*)$/)
    if (kv) meta.push([kv[1], kv[2].trim()])
  }
  return { meta, body: src.slice(m[0].length) }
}

/* ------------------------------------------------------------------ CSV */

export type CsvRow = string[]

/** 判断是否为 CSV/TSV 预览文件。 */
export function isCsvPreviewFile(filePath: string | undefined): boolean {
  if (!filePath) return false
  const lower = filePath.toLowerCase()
  return lower.endsWith('.csv') || lower.endsWith('.tsv')
}

/** 推断分隔符：TSV 固定制表符，其余统计首条记录里引号外的候选符。 */
export function detectCsvDelimiter(csvText: string, filePath: string): string {
  if (filePath.toLowerCase().endsWith('.tsv')) return '\t'

  let sampleRecord = ''
  let insideQuotes = false
  for (let i = 0; i < csvText.length; i += 1) {
    const ch = csvText[i]
    const next = csvText[i + 1]
    if (ch === '"' && insideQuotes && next === '"') {
      sampleRecord += '""'
      i += 1
      continue
    }
    if (ch === '"') {
      insideQuotes = !insideQuotes
      sampleRecord += ch
      continue
    }
    if ((ch === '\n' || ch === '\r') && !insideQuotes) {
      if (sampleRecord.trim() !== '') break
      sampleRecord = ''
      continue
    }
    sampleRecord += ch
  }

  const candidates = [',', '\t', ';', '|']
  const counts = [0, 0, 0, 0]
  insideQuotes = false
  for (let i = 0; i < sampleRecord.length; i += 1) {
    const ch = sampleRecord[i]
    const next = sampleRecord[i + 1]
    if (ch === '"' && insideQuotes && next === '"') {
      i += 1
      continue
    }
    if (ch === '"') {
      insideQuotes = !insideQuotes
      continue
    }
    if (insideQuotes) continue
    for (let c = 0; c < candidates.length; c += 1) {
      if (ch === candidates[c]) counts[c] += 1
    }
  }

  let selected = ','
  let highest = 0
  for (let c = 0; c < candidates.length; c += 1) {
    if (counts[c] > highest) {
      selected = candidates[c]
      highest = counts[c]
    }
  }
  return selected
}

/** 解析 CSV 文本；引号内的分隔符与换行会被保留。 */
export function parseCsvText(csvText: string, delimiter: string): CsvRow[] {
  const rows: CsvRow[] = []
  let row: CsvRow = []
  let field = ''
  let insideQuotes = false

  for (let i = 0; i < csvText.length; i += 1) {
    const ch = csvText[i]
    const next = csvText[i + 1]

    if (ch === '"' && insideQuotes && next === '"') {
      field += '"'
      i += 1
      continue
    }
    if (ch === '"') {
      insideQuotes = !insideQuotes
      continue
    }
    if (ch === delimiter && !insideQuotes) {
      row.push(field)
      field = ''
      continue
    }
    if ((ch === '\n' || ch === '\r') && !insideQuotes) {
      if (ch === '\r' && next === '\n') i += 1
      row.push(field)
      rows.push(row)
      row = []
      field = ''
      continue
    }
    field += ch
  }

  if (field !== '' || row.length > 0) {
    row.push(field)
    rows.push(row)
  }

  // 去掉文件末尾空行产生的空记录
  while (rows.length > 0) {
    const last = rows[rows.length - 1]
    if (last.length !== 1 || last[0] !== '') break
    rows.pop()
  }

  return rows
}

/* ------------------------------------------------------------------ JSON */

export interface JsonNode {
  /** 对象键 / 数组下标；根节点为空串。 */
  key: string
  /** 值类型。 */
  type: 'object' | 'array' | 'string' | 'number' | 'boolean' | 'null'
  /** 叶子节点的展示文本（对象/数组为空）。 */
  value?: string
  /** 子节点（对象 / 数组）。 */
  children?: JsonNode[]
  /** 子节点个数（对象 / 数组）。 */
  count?: number
}

/** 节点上限：超过后不再展开，避免超大 JSON 卡死渲染。 */
export const JSON_MAX_NODES = 4000

function jsonType(v: unknown): JsonNode['type'] {
  if (v === null) return 'null'
  if (Array.isArray(v)) return 'array'
  switch (typeof v) {
    case 'object':
      return 'object'
    case 'string':
      return 'string'
    case 'number':
      return 'number'
    case 'boolean':
      return 'boolean'
    default:
      return 'null'
  }
}

function jsonLeafText(v: unknown, type: JsonNode['type']): string {
  if (type === 'string') return JSON.stringify(v)
  if (type === 'null') return 'null'
  return String(v)
}

function buildJsonNode(key: string, v: unknown, budget: { left: number }): JsonNode {
  const type = jsonType(v)
  if (type === 'object' || type === 'array') {
    const entries: [string, unknown][] =
      type === 'array'
        ? (v as unknown[]).map((item, i) => [String(i), item])
        : Object.entries(v as Record<string, unknown>)
    const node: JsonNode = { key, type, children: [], count: entries.length }
    for (const [k, child] of entries) {
      if (budget.left <= 0) break
      budget.left -= 1
      node.children!.push(buildJsonNode(k, child, budget))
    }
    return node
  }
  return { key, type, value: jsonLeafText(v, type) }
}

/** YAML / TOML 的叶子节点：字符串不再包一层引号。 */
export function buildStructuredNode(key: string, v: unknown, budget: { left: number }): JsonNode {
  const type = jsonType(v)
  if (type === 'object' || type === 'array') {
    const entries: [string, unknown][] =
      type === 'array'
        ? (v as unknown[]).map((item, i) => [String(i), item])
        : Object.entries(v as Record<string, unknown>)
    const node: JsonNode = { key, type, children: [], count: entries.length }
    for (const [k, child] of entries) {
      if (budget.left <= 0) break
      budget.left -= 1
      node.children!.push(buildStructuredNode(k, child, budget))
    }
    return node
  }
  return { key, type, value: type === 'string' ? String(v) : jsonLeafText(v, type) }
}

export interface JsonParseResult {
  root: JsonNode | null
  /** 解析失败时的错误信息。 */
  error?: string
}

/** 解析 JSON 文本为可折叠的节点树。 */
export function parseJsonTree(text: string): JsonParseResult {
  let parsed: unknown
  try {
    parsed = JSON.parse(text)
  } catch (e) {
    return { root: null, error: e instanceof Error ? e.message : String(e) }
  }
  return { root: buildJsonNode('', parsed, { left: JSON_MAX_NODES }) }
}

/* -------------------------------------------------- 拆出的子模块再导出 */

export {
  parseStructuredTree,
  parseTomlTree,
  parseYamlTree,
} from './previewStructured'
export { highlightLangFor, highlightLine, type HighlightToken } from './previewCode'

/* ------------------------------------------------------------------ Ipynb */

export type IpynbCellType = 'markdown' | 'code' | 'raw'
export type IpynbOutputKind = 'stream' | 'error' | 'display' | 'result'
export type IpynbParseStatus = 'ok' | 'invalid-json' | 'unsupported-version' | 'unsupported-shape'

export type IpynbMimeBundle = Record<string, unknown>

export interface IpynbOutput {
  kind: IpynbOutputKind
  stream?: 'stdout' | 'stderr'
  text?: string
  ename?: string
  evalue?: string
  traceback?: string[]
  mime?: string
  data?: unknown
  bundle: IpynbMimeBundle
}

export interface IpynbCell {
  type: IpynbCellType
  source: string
  language?: string
  executionCount?: number | null
  outputs: IpynbOutput[]
}

export interface IpynbParseResult {
  cells: IpynbCell[]
  status: IpynbParseStatus
  error?: string
  version?: number
  language?: string
}

export const IPYNB_MIME_PREFERENCE = [
  'image/png',
  'image/jpeg',
  'image/svg+xml',
  'text/html',
  'application/json',
  'text/latex',
  'text/plain',
] as const

const V3_MIME_KEYS: Record<string, string> = {
  text: 'text/plain',
  html: 'text/html',
  latex: 'text/latex',
  svg: 'image/svg+xml',
  png: 'image/png',
  jpeg: 'image/jpeg',
  json: 'application/json',
}

// CSI 转义序列（颜色、光标移动），IPython 会写进 traceback 与 stream 输出。
// eslint-disable-next-line no-control-regex
const ANSI_RE = /\u001b\[[0-9;?]*[A-Za-z]/g

export function isIpynbFile(path: string): boolean {
  return /\.ipynb$/i.test(path.trim())
}

export function stripAnsi(value: string): string {
  return value.replace(ANSI_RE, '')
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/** nbformat 的文本字段可能是字符串或按行拆开的数组。 */
export function textOf(value: unknown): string {
  if (typeof value === 'string') return value
  if (Array.isArray(value)) return value.map((part) => textOf(part)).join('')
  if (value === undefined || value === null) return ''
  return String(value)
}

/** `application/json` 输出尽量格式化。 */
export function jsonText(value: unknown): string {
  if (typeof value === 'string') {
    try {
      return JSON.stringify(JSON.parse(value), null, 2)
    } catch {
      return value
    }
  }
  try {
    return JSON.stringify(value, null, 2) ?? ''
  } catch {
    return String(value)
  }
}

function selectMime(bundle: IpynbMimeBundle): string {
  for (const mime of IPYNB_MIME_PREFERENCE) {
    const value = bundle[mime]
    if (value !== undefined && value !== null) return mime
  }
  return Object.keys(bundle)[0] ?? ''
}

function notebookLanguage(metadata: Record<string, unknown>): string {
  const kernelspec = isRecord(metadata.kernelspec) ? metadata.kernelspec : null
  const languageInfo = isRecord(metadata.language_info) ? metadata.language_info : null
  return textOf(
    metadata.language ?? kernelspec?.language ?? languageInfo?.name ?? kernelspec?.name ?? '',
  )
}

function displayOutput(kind: 'display' | 'result', bundle: IpynbMimeBundle): IpynbOutput {
  const mime = selectMime(bundle)
  return { kind, mime, data: mime ? bundle[mime] : undefined, bundle }
}

function normalizeOutput(raw: unknown): IpynbOutput | null {
  if (!isRecord(raw)) return null
  const outputType = textOf(raw.output_type)

  if (outputType === 'stream') {
    return {
      kind: 'stream',
      stream: raw.name === 'stderr' || raw.stream === 'stderr' ? 'stderr' : 'stdout',
      text: textOf(raw.text),
      bundle: {},
    }
  }

  if (outputType === 'error' || outputType === 'pyerr') {
    return {
      kind: 'error',
      ename: textOf(raw.ename),
      evalue: textOf(raw.evalue),
      traceback: Array.isArray(raw.traceback) ? raw.traceback.map((line) => textOf(line)) : [],
      bundle: {},
    }
  }

  if (outputType === 'execute_result' || outputType === 'pyout' || outputType === 'display_data') {
    const kind: 'display' | 'result' = outputType === 'display_data' ? 'display' : 'result'
    const bundle: IpynbMimeBundle = {}
    if (isRecord(raw.data)) Object.assign(bundle, raw.data)
    for (const [key, mime] of Object.entries(V3_MIME_KEYS)) {
      if (raw[key] !== undefined) bundle[mime] = raw[key]
    }
    return displayOutput(kind, bundle)
  }

  return null
}

function cellOutputs(raw: Record<string, unknown>): IpynbOutput[] {
  if (!Array.isArray(raw.outputs)) return []
  const outputs: IpynbOutput[] = []
  for (const item of raw.outputs) {
    const output = normalizeOutput(item)
    if (output) outputs.push(output)
  }
  return outputs
}

function executionCountOf(raw: Record<string, unknown>): number | null {
  return typeof raw.execution_count === 'number' ? raw.execution_count : null
}

function parseV4Cell(raw: Record<string, unknown>, language: string): IpynbCell {
  const cellType = textOf(raw.cell_type)
  const type: IpynbCellType = cellType === 'code' ? 'code' : cellType === 'raw' ? 'raw' : 'markdown'
  return {
    type,
    source: textOf(raw.source),
    language: type === 'code' ? language || undefined : undefined,
    executionCount: type === 'code' ? executionCountOf(raw) : undefined,
    outputs: type === 'code' ? cellOutputs(raw) : [],
  }
}

function parseV3Cell(raw: Record<string, unknown>, language: string): IpynbCell {
  const cellType = textOf(raw.cell_type)
  if (cellType === 'heading') {
    const level = Math.min(6, Math.max(1, Number(raw.level) || 1))
    return {
      type: 'markdown',
      source: `${'#'.repeat(level)} ${textOf(raw.source)}`,
      outputs: [],
    }
  }
  const type: IpynbCellType = cellType === 'code' ? 'code' : cellType === 'raw' ? 'raw' : 'markdown'
  const cellLanguage = textOf(raw.language) || language
  return {
    type,
    source: type === 'code' ? textOf(raw.input) : textOf(raw.source),
    language: type === 'code' ? cellLanguage || undefined : undefined,
    executionCount: type === 'code' ? executionCountOf(raw) : undefined,
    outputs: type === 'code' ? cellOutputs(raw) : [],
  }
}

/** 解析 Jupyter notebook（nbformat 3 / 4）。 */
export function parseIpynb(text: string): IpynbParseResult {
  let raw: unknown
  try {
    raw = JSON.parse(text)
  } catch (error) {
    return {
      cells: [],
      status: 'invalid-json',
      error: error instanceof Error ? error.message : String(error),
    }
  }

  if (!isRecord(raw)) {
    return { cells: [], status: 'unsupported-shape', error: 'Notebook root is not an object' }
  }

  const parsedVersion =
    typeof raw.nbformat === 'number'
      ? raw.nbformat
      : typeof raw.nbformat === 'string'
        ? Number(raw.nbformat)
        : undefined
  const version =
    parsedVersion !== undefined && !Number.isNaN(parsedVersion) ? parsedVersion : undefined
  if (version !== undefined && version !== 3 && version !== 4) {
    return {
      cells: [],
      status: 'unsupported-version',
      version,
      error: `Unsupported nbformat version ${version}`,
    }
  }

  const metadata = isRecord(raw.metadata) ? raw.metadata : {}
  const language = notebookLanguage(metadata)

  const v4Cells: unknown[] | null = Array.isArray(raw.cells) ? raw.cells : null
  let v3Cells: unknown[] | null = null
  if (Array.isArray(raw.worksheets)) {
    v3Cells = []
    for (const sheet of raw.worksheets) {
      if (isRecord(sheet) && Array.isArray(sheet.cells)) v3Cells.push(...sheet.cells)
    }
  }

  if (!v4Cells && !v3Cells) {
    return { cells: [], status: 'unsupported-shape', error: 'Notebook has no cells array' }
  }

  const useV3 = !v4Cells || (version === 3 && v3Cells !== null)
  const rawCells = useV3 ? (v3Cells ?? []) : (v4Cells ?? [])
  const cells: IpynbCell[] = []
  for (const item of rawCells) {
    if (!isRecord(item)) continue
    cells.push(useV3 ? parseV3Cell(item, language) : parseV4Cell(item, language))
  }

  return { cells, status: 'ok', version, language }
}

/** stream / error / 纯文本输出的可读文本（去掉终端转义）。 */
export function outputText(output: IpynbOutput): string {
  if (output.kind === 'stream') return stripAnsi(output.text ?? '')
  if (output.kind === 'error') {
    const headline = output.ename
      ? `${output.ename}${output.evalue ? `: ${output.evalue}` : ''}`
      : (output.evalue ?? '')
    return stripAnsi(
      [headline, ...(output.traceback ?? [])].filter((line) => line.length > 0).join('\n'),
    )
  }
  if (output.mime === 'application/json') return jsonText(output.data)
  return stripAnsi(textOf(output.data))
}

/** 位图输出的 `data:` URL。 */
export function imageDataUrl(output: IpynbOutput): string | null {
  if (output.mime !== 'image/png' && output.mime !== 'image/jpeg') return null
  const payload = textOf(output.data).replace(/\s+/g, '')
  if (!payload) return null
  return `data:${output.mime};base64,${payload}`
}

/** SVG 输出的原始标记（调用方必须消毒后再注入）。 */
export function svgOutputText(output: IpynbOutput): string | null {
  if (output.mime !== 'image/svg+xml') return null
  const value = textOf(output.data)
  return value || null
}

/** 选中载荷无法渲染时的文本兜底。 */
export function fallbackText(output: IpynbOutput): string {
  if (output.kind === 'stream' || output.kind === 'error') return outputText(output)
  for (const mime of ['text/plain', 'text/latex'] as const) {
    const value = output.bundle[mime]
    if (value !== undefined && value !== null) return textOf(value)
  }
  return outputText(output)
}

/* ------------------------------------------------------------------ 日志 */

/** 日志级别（用于着色）。 */
export type LogLevel = 'error' | 'warn' | 'info' | 'debug' | 'plain'

const LEVEL_RE = /\b(ERROR|ERR|FATAL|PANIC|CRITICAL)\b/i
const WARN_RE = /\b(WARN|WARNING)\b/i
const INFO_RE = /\b(INFO|NOTICE)\b/i
const DEBUG_RE = /\b(DEBUG|TRACE)\b/i

/** 推断一行日志的级别。 */
export function logLineLevel(line: string): LogLevel {
  if (LEVEL_RE.test(line)) return 'error'
  if (WARN_RE.test(line)) return 'warn'
  if (INFO_RE.test(line)) return 'info'
  if (DEBUG_RE.test(line)) return 'debug'
  return 'plain'
}

/* ------------------------------------------------------------------ HTML */

/**
 * 把工作区 HTML 的预览内容包成 srcdoc。
 *
 * 预览用 `allow-scripts` 沙箱（不给 `allow-same-origin`），因此脚本能跑但拿不到
 * 应用自身的同源权限与登录态。
 */
export function htmlPreviewSrcdoc(html: string, baseHref?: string): string {
  // 注入 `<base target="_blank">`，让预览里的链接不会把 iframe 导航走。
  // `baseHref` 指向文件所在目录的 raw 地址，同目录的 CSS/JS/图片才能解析出来。
  const base = `<base${baseHref ? ` href="${baseHref}"` : ''} target="_blank">`
  if (/<head[^>]*>/i.test(html)) {
    return html.replace(/<head([^>]*)>/i, `<head$1>${base}`)
  }
  return `<!doctype html><html><head>${base}</head><body>${html}</body></html>`
}
