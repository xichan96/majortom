import { describe, expect, it } from 'vitest'
import { describeToolStep, formatDuration, formatElapsed, groupTimeline, summarizeTools } from './toolGroups'
import type { Item, ToolItem } from './types'

const tool = (id: string, name: string, over: Partial<ToolItem> = {}): ToolItem => ({
  kind: 'tool',
  id,
  name,
  status: 'completed',
  ...over,
})

describe('groupTimeline', () => {
  it('连续工具调用合成一组，被消息隔开后另起一组', () => {
    const items: Item[] = [
      { kind: 'user', id: 'u1', content: '查一下' },
      tool('t1', 'Grep'),
      tool('t2', 'Read'),
      { kind: 'assistant', id: 'a1', content: '结论' },
      tool('t3', 'Bash'),
      { kind: 'notice', id: 'n1', content: '提示' },
    ]
    const nodes = groupTimeline(items)
    expect(nodes.map((n) => n.type)).toEqual(['item', 'tools', 'item', 'tools', 'item'])
    const first = nodes[1]
    expect(first.key).toBe('tools:t1')
    expect(first.type === 'tools' && first.tools.map((t) => t.id)).toEqual(['t1', 't2'])
    const second = nodes[3]
    expect(second.type === 'tools' && second.tools.map((t) => t.id)).toEqual(['t3'])
  })

  it('没有工具调用时原样返回', () => {
    const nodes = groupTimeline([{ kind: 'user', id: 'u1', content: 'hi' }])
    expect(nodes).toEqual([
      { type: 'item', key: 'u1', item: { kind: 'user', id: 'u1', content: 'hi' } },
    ])
  })
})

describe('summarizeTools', () => {
  it('统计步数、工具计数、运行/失败状态与总耗时', () => {
    const stats = summarizeTools([
      tool('t1', 'Grep', { startedAt: 1000, endedAt: 1420 }),
      tool('t2', 'Grep', { startedAt: 1500, endedAt: 2100 }),
      tool('t3', 'Read', { status: 'running', startedAt: 2200 }),
    ])
    expect(stats.total).toBe(3)
    expect(stats.completed).toBe(2)
    expect(stats.failed).toBe(0)
    expect(stats.running).toBe(true)
    expect(stats.runningIndex).toBe(3)
    expect(stats.counts).toEqual([
      { name: 'Grep', count: 2 },
      { name: 'Read', count: 1 },
    ])
    expect(stats.durationMs).toBe(1100)
  })

  it('没有时间戳时耗时为 null；失败数单独计数', () => {
    const stats = summarizeTools([tool('t1', 'Bash', { status: 'failed' }), tool('t2', 'Bash')])
    expect(stats.running).toBe(false)
    expect(stats.failed).toBe(1)
    expect(stats.completed).toBe(1)
    expect(stats.durationMs).toBeNull()
    expect(stats.counts).toEqual([{ name: 'Bash', count: 2 }])
  })
})

describe('formatDuration', () => {
  it('按量级切换单位', () => {
    expect(formatDuration(8400)).toBe('8.4s')
    expect(formatDuration(15000)).toBe('15s')
    expect(formatDuration(92000)).toBe('1m 32s')
    expect(formatDuration(120000)).toBe('2m')
    expect(formatDuration(-1)).toBe('')
  })
})

describe('formatElapsed', () => {
  it('执行中累计耗时按整秒递增', () => {
    expect(formatElapsed(0)).toBe('0s')
    expect(formatElapsed(3900)).toBe('3s')
    expect(formatElapsed(59999)).toBe('59s')
    expect(formatElapsed(65000)).toBe('1m 5s')
    expect(formatElapsed(120000)).toBe('2m')
    expect(formatElapsed(-1)).toBe('')
  })
})

describe('describeToolStep', () => {
  it('Bash 取命令行，附加参数与结果体积', () => {
    const step = describeToolStep('Bash', '{"command":"go test ./...","cwd":"/w"}', undefined, 'ok\nok2')
    expect(step.target).toBe('go test ./...')
    expect(step.meta).toBe('/w · 2 行 · 6 B')
  })

  it('Read 取路径，结果体积进 meta，并标记文件目标', () => {
    const step = describeToolStep('Read', '{"file_path":"internal/app/x.go"}', undefined, 'line1\nline2')
    expect(step).toEqual({ target: 'internal/app/x.go', meta: '2 行 · 11 B', targetKind: 'file' })
  })

  it('目录类工具标记目录目标，命令/关键词不标记', () => {
    expect(describeToolStep('list_directory', '{"path":"internal"}').targetKind).toBe('dir')
    expect(describeToolStep('Bash', '{"command":"ls"}').targetKind).toBeUndefined()
    expect(describeToolStep('Grep', '{"pattern":"foo","path":"internal"}').targetKind).toBeUndefined()
  })

  it('Grep 取关键词，目录放 meta', () => {
    const step = describeToolStep('Grep', '{"pattern":"foo","path":"internal"}')
    expect(step).toEqual({ target: 'foo', meta: 'internal' })
  })

  it('多行命令压成一行', () => {
    const step = describeToolStep('Bash', '{"command":"make build\\nmake test"}')
    expect(step.target).toBe('make build make test')
  })

  it('没有 args 时用服务端 summary 兜底并去掉工具名前缀', () => {
    const step = describeToolStep('Read', undefined, 'Read(file_path=a.go)')
    expect(step.target).toBe('file_path=a.go')
  })
})
