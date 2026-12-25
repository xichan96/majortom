import { describe, expect, it } from 'vitest'
import { mapHistory, parseInputEnvelope } from './history'

const envelope = [
  'Input: ',
  JSON.stringify({
    input: '',
    role: 'user',
    parts: [
      { text: '前端显示有点差 都是横线', type: 'text' },
      { image_data: { data: 'iVBORw0KGgo=', mime_type: 'image/png' }, type: 'image_data' },
    ],
  }),
].join('')

describe('parseInputEnvelope: cortex 的 Input 包装', () => {
  it('拆出文本与图片附件', () => {
    expect(parseInputEnvelope(envelope)).toEqual({
      text: '前端显示有点差 都是横线',
      attachments: [{ mime_type: 'image/png', data: 'iVBORw0KGgo=' }],
    })
  })

  it('普通文本与畸形 JSON 原样返回 null', () => {
    expect(parseInputEnvelope('重新构建了吗')).toBeNull()
    expect(parseInputEnvelope('Input: {bad')).toBeNull()
    expect(parseInputEnvelope('Input: []')).toBeNull()
    expect(parseInputEnvelope('Input: {"parts":[]}')).toBeNull()
  })

  it('没有 parts 时用 input 字段', () => {
    expect(parseInputEnvelope('Input: {"input":"查 web-01"}')).toEqual({
      text: '查 web-01',
      attachments: [],
    })
  })
})

describe('mapHistory: 历史回放', () => {
  it('带图片的输入拆成文本 + 附件，不显示整段 JSON', () => {
    const items = mapHistory([{ Role: 'user', Content: envelope }])
    expect(items).toEqual([
      {
        kind: 'user',
        id: expect.any(String),
        content: '前端显示有点差 都是横线',
        attachments: [{ mime_type: 'image/png', data: 'iVBORw0KGgo=' }],
      },
    ])
  })

  it('一轮的工具调用排在最终回复之前', () => {
    const items = mapHistory([
      { Role: 'user', Content: '重建一下' },
      {
        Role: 'assistant',
        Content: '构建完成。',
        ToolCalls: [
          { ID: 't1', Name: 'Bash', Arguments: { command: 'make build' } },
          { ID: 't2', Name: 'Read', Arguments: { file_path: 'a.go' } },
        ],
      },
      { Role: 'tool', ToolCallID: 't1', ToolName: 'Bash', Content: 'ok' },
      { Role: 'tool', ToolCallID: 't2', ToolName: 'Read', Content: 'package a' },
    ])
    expect(items.map((it) => it.kind)).toEqual(['user', 'tool', 'tool', 'assistant'])
    expect(items[3]).toMatchObject({ kind: 'assistant', content: '构建完成。' })
    expect(items[1]).toMatchObject({ kind: 'tool', id: 't1', content: 'ok', status: 'completed' })
    expect(items[2]).toMatchObject({ kind: 'tool', id: 't2', content: 'package a' })
  })

  it('没有工具调用的 assistant 消息保持文本', () => {
    const items = mapHistory([
      { Role: 'user', Content: '你好' },
      { Role: 'assistant', Content: '你好，有什么可以帮你？' },
    ])
    expect(items.map((it) => it.kind)).toEqual(['user', 'assistant'])
  })
})

describe('mapHistory: turn_id 关联', () => {
  const turnA = '8f4c2a1b9d3e4f60a1b2c3d4e5f60718'
  const turnB = 'ffffffffffffffffffffffffffffffff'

  it('keeps turnId on tool items from RawMsg.turn_id', () => {
    const items = mapHistory([
      { Role: 'user', Content: '跑一下', turn_id: turnA },
      {
        Role: 'assistant',
        Content: '好了',
        turn_id: turnA,
        ToolCalls: [{ ID: 't1', Name: 'Bash', Arguments: { command: 'ls' } }],
      },
      { Role: 'tool', ToolCallID: 't1', ToolName: 'Bash', Content: 'ok', turn_id: turnA },
    ])
    const tool = items.find((it) => it.kind === 'tool')
    expect(tool).toMatchObject({ kind: 'tool', id: 't1', turnId: turnA })
  })

  it('keeps the tool_call turn id when the result message has none', () => {
    const items = mapHistory([
      {
        Role: 'assistant',
        Content: '',
        turn_id: turnA,
        ToolCalls: [{ ID: 't1', Name: 'Read', Arguments: { file_path: 'a.go' } }],
      },
      { Role: 'tool', ToolCallID: 't1', ToolName: 'Read', Content: 'package a' },
    ])
    expect(items[0]).toMatchObject({ kind: 'tool', turnId: turnA })
  })

  it('does not guess a turn id for legacy history', () => {
    const items = mapHistory([
      {
        Role: 'assistant',
        Content: '旧回复',
        ToolCalls: [{ ID: 't1', Name: 'Bash', Arguments: { command: 'ls' } }],
      },
      { Role: 'tool', ToolCallID: 't1', ToolName: 'Bash', Content: 'ok' },
    ])
    expect(items[0]).toMatchObject({ kind: 'tool' })
    expect((items[0] as { turnId?: string }).turnId).toBeUndefined()
  })

  it('keeps the same call_id from different turns separate', () => {
    const items = mapHistory([
      {
        Role: 'assistant',
        Content: '',
        turn_id: turnA,
        ToolCalls: [{ ID: 'call_1', Name: 'Read', Arguments: { file_path: 'a.go' } }],
      },
      { Role: 'tool', ToolCallID: 'call_1', ToolName: 'Read', Content: 'A', turn_id: turnA },
      {
        Role: 'assistant',
        Content: '',
        turn_id: turnB,
        ToolCalls: [{ ID: 'call_1', Name: 'Read', Arguments: { file_path: 'b.go' } }],
      },
      { Role: 'tool', ToolCallID: 'call_1', ToolName: 'Read', Content: 'B', turn_id: turnB },
    ])
    const tools = items.filter((it) => it.kind === 'tool')
    expect(tools.map((t) => (t as { turnId?: string }).turnId)).toEqual([turnA, turnB])
  })
})
