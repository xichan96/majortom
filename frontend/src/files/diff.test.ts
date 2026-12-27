import { describe, expect, it } from 'vitest'
import { diffLines, diffStats, splitLines, toHunks, toSideBySide } from './diff'

describe('splitLines', () => {
  it('统一换行符并丢掉末尾空行', () => {
    expect(splitLines('a\r\nb\r\n')).toEqual(['a', 'b'])
    expect(splitLines('')).toEqual([])
    expect(splitLines('a\n\nb')).toEqual(['a', '', 'b'])
  })
})

describe('diffLines', () => {
  it('相同内容全部是上下文行', () => {
    const lines = diffLines('a\nb\n', 'a\nb\n')
    expect(lines.map((l) => l.kind)).toEqual(['context', 'context'])
    expect(diffStats(lines)).toEqual({ additions: 0, deletions: 0 })
  })

  it('中间插入一行', () => {
    const lines = diffLines('a\nb\n', 'a\nx\nb\n')
    expect(lines.map((l) => l.kind)).toEqual(['context', 'add', 'context'])
    expect(lines[1].text).toBe('x')
    expect(lines[1].newNo).toBe(2)
    expect(diffStats(lines)).toEqual({ additions: 1, deletions: 0 })
  })

  it('替换一行给出删除 + 新增', () => {
    const lines = diffLines('a\nb\n', 'a\nc\n')
    expect(diffStats(lines)).toEqual({ additions: 1, deletions: 1 })
    expect(lines.filter((l) => l.kind === 'del').map((l) => l.text)).toEqual(['b'])
    expect(lines.filter((l) => l.kind === 'add').map((l) => l.text)).toEqual(['c'])
  })

  it('空原文 → 全部新增；空新文 → 全部删除', () => {
    expect(diffStats(diffLines('', 'a\nb\n'))).toEqual({ additions: 2, deletions: 0 })
    expect(diffStats(diffLines('a\nb\n', ''))).toEqual({ additions: 0, deletions: 2 })
  })

  it('行号连续且与两侧文件对得上', () => {
    const lines = diffLines('1\n2\n3\n4\n', '1\n2x\n3\n4\n5\n')
    const oldNos = lines.filter((l) => l.oldNo !== undefined).map((l) => l.oldNo)
    const newNos = lines.filter((l) => l.newNo !== undefined).map((l) => l.newNo)
    expect(oldNos).toEqual([1, 2, 3, 4])
    expect(newNos).toEqual([1, 2, 3, 4, 5])
  })
})

describe('toHunks', () => {
  it('没有变更时返回空', () => {
    expect(toHunks(diffLines('a\n', 'a\n'))).toEqual([])
  })

  it('变更前后各带上下文行', () => {
    const lines = diffLines('1\n2\n3\n4\n5\n6\n7\n8\n', '1\n2\n3\n4\nX\n6\n7\n8\n')
    const hunks = toHunks(lines, 2)
    expect(hunks).toHaveLength(1)
    expect(hunks[0].lines.map((l) => l.text)).toEqual(['3', '4', '5', 'X', '6', '7'])
    expect(hunks[0].oldStart).toBe(3)
  })

  it('相隔很远的变更拆成两段', () => {
    const oldText = Array.from({ length: 30 }, (_, i) => `line${i}`).join('\n')
    const newText = oldText.replace('line1', 'X').replace('line25', 'Y')
    const hunks = toHunks(diffLines(oldText, newText), 3)
    expect(hunks).toHaveLength(2)
  })
})

describe('toSideBySide', () => {
  it('删除与新增配对成同一行', () => {
    const rows = toSideBySide(diffLines('a\nb\n', 'a\nc\n'))
    expect(rows).toHaveLength(2)
    expect(rows[0].left?.text).toBe('a')
    expect(rows[0].right?.text).toBe('a')
    expect(rows[1].left?.text).toBe('b')
    expect(rows[1].right?.text).toBe('c')
  })

  it('纯新增时左侧为空', () => {
    const rows = toSideBySide(diffLines('a\n', 'a\nb\n'))
    expect(rows[1].left).toBeUndefined()
    expect(rows[1].right?.text).toBe('b')
  })
})
