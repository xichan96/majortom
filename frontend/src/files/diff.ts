/**
 * 纯文本行级 diff。
 *
 * 后端 `/api/files/diff` 返回的是「HEAD 全文 + 当前全文」（与 dinotty 的
 * `git-file-diff` 契约一致），不是 unified patch，所以逐行比较放在前端做。
 *
 * 算法：先剥掉公共前后缀（绝大多数编辑只动一小段，剥完剩下的规模很小），
 * 再对中间段跑 LCS 动态规划。所有函数都是纯函数，方便单测。
 */

/** 一行 diff 的输出。`oldNo` / `newNo` 为 1 基行号，删除行没有新行号，新增行没有旧行号。 */
export interface DiffLine {
  kind: 'context' | 'add' | 'del'
  text: string
  oldNo?: number
  newNo?: number
}

/** 一段连续的变更（hunk）：`lines` 已含前后各若干行上下文。 */
export interface DiffHunk {
  /** 该段在旧文件里的起始行号（1 基）。 */
  oldStart: number
  /** 该段在新文件里的起始行号（1 基）。 */
  newStart: number
  lines: DiffLine[]
}

export interface DiffStats {
  additions: number
  deletions: number
}

/** 单侧参与 LCS 的最大行数；超过后退化成「整段删除 + 整段新增」，避免 DP 表爆掉。 */
const MAX_LCS_LINES = 4000

/** 把文本切成行数组（统一换行符，丢掉末尾空行）。 */
export function splitLines(text: string): string[] {
  if (text === '') return []
  const lines = text.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n')
  if (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
  return lines
}

/** 逐行比较两份文本，返回完整的行序列（含上下文行）。 */
export function diffLines(oldText: string, newText: string): DiffLine[] {
  const a = splitLines(oldText)
  const b = splitLines(newText)

  // 公共前缀 / 后缀：把 LCS 的规模压到真正变化的那一段。
  let prefix = 0
  while (prefix < a.length && prefix < b.length && a[prefix] === b[prefix]) prefix++
  let suffix = 0
  while (
    suffix < a.length - prefix &&
    suffix < b.length - prefix &&
    a[a.length - 1 - suffix] === b[b.length - 1 - suffix]
  ) {
    suffix++
  }

  const out: DiffLine[] = []
  for (let i = 0; i < prefix; i++) {
    out.push({ kind: 'context', text: a[i], oldNo: i + 1, newNo: i + 1 })
  }

  const midA = a.slice(prefix, a.length - suffix)
  const midB = b.slice(prefix, b.length - suffix)
  out.push(...diffMiddle(midA, midB, prefix, prefix))

  for (let i = 0; i < suffix; i++) {
    const oldNo = a.length - suffix + i + 1
    const newNo = b.length - suffix + i + 1
    out.push({ kind: 'context', text: a[a.length - suffix + i], oldNo, newNo })
  }
  return out
}

/** 比较中间段：短的时候跑 LCS，长的时候退化成一整块替换。 */
function diffMiddle(a: string[], b: string[], oldOffset: number, newOffset: number): DiffLine[] {
  if (a.length === 0) {
    return b.map((text, i) => ({ kind: 'add', text, newNo: newOffset + i + 1 }))
  }
  if (b.length === 0) {
    return a.map((text, i) => ({ kind: 'del', text, oldNo: oldOffset + i + 1 }))
  }
  if (a.length > MAX_LCS_LINES || b.length > MAX_LCS_LINES) {
    return [
      ...a.map((text, i) => ({ kind: 'del' as const, text, oldNo: oldOffset + i + 1 })),
      ...b.map((text, i) => ({ kind: 'add' as const, text, newNo: newOffset + i + 1 })),
    ]
  }

  // LCS 表：dp[i][j] = a[i:] 与 b[j:] 的最长公共子序列长度。
  const dp: Uint32Array[] = []
  for (let i = 0; i <= a.length; i++) dp.push(new Uint32Array(b.length + 1))
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1])
    }
  }

  const out: DiffLine[] = []
  let i = 0
  let j = 0
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      out.push({ kind: 'context', text: a[i], oldNo: oldOffset + i + 1, newNo: newOffset + j + 1 })
      i++
      j++
    } else if (dp[i + 1][j] >= dp[i][j + 1]) {
      out.push({ kind: 'del', text: a[i], oldNo: oldOffset + i + 1 })
      i++
    } else {
      out.push({ kind: 'add', text: b[j], newNo: newOffset + j + 1 })
      j++
    }
  }
  for (; i < a.length; i++) out.push({ kind: 'del', text: a[i], oldNo: oldOffset + i + 1 })
  for (; j < b.length; j++) out.push({ kind: 'add', text: b[j], newNo: newOffset + j + 1 })
  return out
}

/** 统计新增 / 删除行数。 */
export function diffStats(lines: DiffLine[]): DiffStats {
  let additions = 0
  let deletions = 0
  for (const line of lines) {
    if (line.kind === 'add') additions++
    else if (line.kind === 'del') deletions++
  }
  return { additions, deletions }
}

/**
 * 把完整行序列切成 hunk：每段变更前后各带 `context` 行上下文，相邻变更
 * 之间的间隔不超过 `2 * context` 时合并成同一段。
 */
export function toHunks(lines: DiffLine[], context = 3): DiffHunk[] {
  const changed: number[] = []
  lines.forEach((line, idx) => {
    if (line.kind !== 'context') changed.push(idx)
  })
  if (changed.length === 0) return []

  const ranges: [number, number][] = []
  for (const idx of changed) {
    const start = Math.max(0, idx - context)
    const end = Math.min(lines.length - 1, idx + context)
    const last = ranges[ranges.length - 1]
    if (last && start <= last[1] + 1) last[1] = Math.max(last[1], end)
    else ranges.push([start, end])
  }

  return ranges.map(([start, end]) => {
    const slice = lines.slice(start, end + 1)
    return {
      oldStart: slice.find((l) => l.oldNo !== undefined)?.oldNo ?? 1,
      newStart: slice.find((l) => l.newNo !== undefined)?.newNo ?? 1,
      lines: slice,
    }
  })
}

/**
 * 并排视图的一行：左右两侧各自一条（`undefined` 表示该侧在这一行没有内容）。
 * 删除行放左、新增行放右，上下文行两侧都有。
 */
export interface SideBySideRow {
  left?: DiffLine
  right?: DiffLine
}

export function toSideBySide(lines: DiffLine[]): SideBySideRow[] {
  const rows: SideBySideRow[] = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]
    if (line.kind === 'context') {
      rows.push({ left: line, right: line })
      i++
      continue
    }
    // 一段连续的变更：删除行与新增行配对成左右并排。
    const dels: DiffLine[] = []
    const adds: DiffLine[] = []
    while (i < lines.length && lines[i].kind !== 'context') {
      if (lines[i].kind === 'del') dels.push(lines[i])
      else adds.push(lines[i])
      i++
    }
    const n = Math.max(dels.length, adds.length)
    for (let k = 0; k < n; k++) rows.push({ left: dels[k], right: adds[k] })
  }
  return rows
}
