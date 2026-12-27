/**
 * YAML / TOML 解析（结构化预览用）。
 *
 * 从 `preview.ts` 拆出，避免单文件超过 800 行上限；纯函数，不碰 DOM。
 */
import { buildStructuredNode, JSON_MAX_NODES, type JsonParseResult } from './preview'

/* -------------------------------------------------------------- YAML / TOML */

/** 去掉 YAML/TOML 行尾注释（引号内的 `#` 不算）。 */
function stripComment(line: string): string {
  let quote: string | null = null
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i]
    if (quote) {
      if (ch === quote && line[i - 1] !== '\\') quote = null
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      continue
    }
    if (ch === '#') return line.slice(0, i)
  }
  return line
}

/** 标量兜底：数字 / 布尔 / null 转成对应类型，其余保持字符串。 */
function scalarOf(raw: string): unknown {
  const s = raw.trim()
  if (s === '') return ''
  if (/^true$/i.test(s)) return true
  if (/^false$/i.test(s)) return false
  if (/^(null|~)$/i.test(s)) return null
  if (/^-?\d+(\.\d+)?$/.test(s) && !/^[-+]?0\d/.test(s)) return Number(s)
  if (
    (s.startsWith('"') && s.endsWith('"') && s.length > 1) ||
    (s.startsWith("'") && s.endsWith("'") && s.length > 1)
  ) {
    const inner = s.slice(1, -1)
    // 引号内不再做类型推断（`"8080"` 保持字符串）
    return inner
  }
  if (s.startsWith('[') && s.endsWith(']')) {
    return splitFlow(s.slice(1, -1)).map(scalarOf)
  }
  return s
}

/** 拆开 `[a, b, c]` 这类行内集合（尊重引号与嵌套括号）。 */
function splitFlow(inner: string): string[] {
  const out: string[] = []
  let depth = 0
  let quote: string | null = null
  let cur = ''
  for (let i = 0; i < inner.length; i += 1) {
    const ch = inner[i]
    if (quote) {
      cur += ch
      if (ch === quote && inner[i - 1] !== '\\') quote = null
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      cur += ch
      continue
    }
    if (ch === '[' || ch === '{') depth += 1
    if (ch === ']' || ch === '}') depth -= 1
    if (ch === ',' && depth === 0) {
      out.push(cur)
      cur = ''
      continue
    }
    cur += ch
  }
  if (cur.trim() !== '') out.push(cur)
  return out
}

interface YamlFrame {
  indent: number
  holder: Record<string, unknown>
  /** 刚声明的键：子块若是 `- ` 序列就挂到它下面。 */
  pendingKey?: string
}

/**
 * 解析 YAML 子集（缩进映射 / 序列 / 行内集合 / 注释）。
 *
 * 不追求完整 YAML 1.2（锚点、多文档、折叠块），够预览配置文件即可；
 * 无法解析的行按「键: 值」兜底成字符串，不会抛错。
 */
export function parseYamlTree(text: string): JsonParseResult {
  const root: Record<string, unknown> = {}
  const stack: YamlFrame[] = [{ indent: -1, holder: root }]
  const lines = text.replace(/\r\n/g, '\n').split('\n')

  for (const rawLine of lines) {
    const line = stripComment(rawLine)
    if (line.trim() === '' || line.trim() === '---' || line.trim() === '...') continue
    const indent = line.length - line.trimStart().length
    const body = line.trim()

    while (stack.length > 1 && indent <= stack[stack.length - 1].indent) stack.pop()
    const frame = stack[stack.length - 1]

    if (body.startsWith('- ')) {
      const item = body.slice(2).trim()
      // 子块是序列：把刚声明的键从占位对象换成数组
      let list: unknown[] | null = null
      // 声明了键却没给值（`list:` 后面跟 `- a`）：把占位对象换成数组
      const parent = stack.length > 1 ? stack[stack.length - 2] : null
      if (parent?.pendingKey !== undefined) {
        list = []
        parent.holder[parent.pendingKey] = list
        parent.pendingKey = undefined
        stack.pop()
      } else {
        for (const v of Object.values(frame.holder)) {
          if (Array.isArray(v)) {
            list = v
            break
          }
        }
      }
      if (!list) list = []
      if (item.includes(': ') && !item.startsWith('[') && !item.startsWith('{')) {
        const [k, ...rest] = item.split(':')
        const obj: Record<string, unknown> = { [k.trim()]: scalarOf(rest.join(':')) }
        list.push(obj)
        stack.push({ indent, holder: obj })
      } else {
        list.push(scalarOf(item))
      }
      continue
    }

    const colon = body.indexOf(':')
    if (colon < 0) continue
    const key = body.slice(0, colon).trim()
    const rest = body.slice(colon + 1).trim()
    if (rest === '') {
      const child: Record<string, unknown> = {}
      frame.holder[key] = child
      frame.pendingKey = key
      stack.push({ indent, holder: child })
      continue
    }
    frame.pendingKey = undefined
    frame.holder[key] = scalarOf(rest)
  }

  return { root: buildStructuredNode('', root, { left: JSON_MAX_NODES }) }
}

/** 解析 TOML 子集（表头 `[a.b]` / 键值 / 行内数组）。 */
export function parseTomlTree(text: string): JsonParseResult {
  const root: Record<string, unknown> = {}
  let table: Record<string, unknown> = root
  const lines = text.replace(/\r\n/g, '\n').split('\n')

  for (const rawLine of lines) {
    const line = stripComment(rawLine).trim()
    if (line === '') continue
    const header = line.match(/^\[([^\]]+)\]$/)
    if (header) {
      const parts = header[1].split('.').map((p) => p.trim().replace(/^["']|["']$/g, ''))
      let cur = root
      for (const part of parts) {
        const next = cur[part]
        if (typeof next === 'object' && next !== null && !Array.isArray(next)) {
          cur = next as Record<string, unknown>
        } else {
          const created: Record<string, unknown> = {}
          cur[part] = created
          cur = created
        }
      }
      table = cur
      continue
    }
    const eq = line.indexOf('=')
    if (eq < 0) continue
    const key = line.slice(0, eq).trim().replace(/^["']|["']$/g, '')
    table[key] = scalarOf(line.slice(eq + 1))
  }

  return { root: buildStructuredNode('', root, { left: JSON_MAX_NODES }) }
}

/** 按扩展名选择 YAML / TOML 解析器。 */
export function parseStructuredTree(name: string, text: string): JsonParseResult {
  return name.toLowerCase().endsWith('.toml') ? parseTomlTree(text) : parseYamlTree(text)
}
