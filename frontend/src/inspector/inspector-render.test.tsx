import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { InspectorDetail, unlinkedText } from './InspectorDetail'
import { InspectorList } from './InspectorList'
import { InspectorPanel } from './InspectorPanel'
import { buildInspectorModel, toolIndexKey } from './model'
import type { InspectorSpan, InspectorState, TurnMeta } from './types'

const TURN_ID = '8f4c2a1b9d3e4f60a1b2c3d4e5f60718'
const T0 = 1_766_660_000_000_000

/** renderToString 会在相邻文本节点间插 <!-- -->，断言前先去掉。 */
const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

const turn = (over: Partial<TurnMeta> = {}): TurnMeta => ({
  turnId: TURN_ID,
  turn: 3,
  startedAtUs: T0,
  endedAtUs: T0 + 30_700_000,
  status: 'ok',
  complete: true,
  ...over,
})

const spans: InspectorSpan[] = [
  {
    schema: 2,
    ts_us: T0,
    kind: 'llm',
    turn_id: TURN_ID,
    dur_us: 3_800_000,
    first_us: 620_000,
    status: 'ok',
    attrs: { iteration: 1, prompt_tokens: 4200, completion_tokens: 146 },
  },
  {
    schema: 2,
    ts_us: T0 + 3_900_000,
    kind: 'tool',
    turn_id: TURN_ID,
    call_id: 'call_1',
    name: 'Read',
    dur_us: 42_000,
    status: 'ok',
  },
  {
    schema: 2,
    ts_us: T0 + 3_930_000,
    kind: 'tool_exec',
    turn_id: TURN_ID,
    call_id: 'call_1',
    name: 'Read',
    dur_us: 38_000,
    pre_us: 4_000,
    status: 'ok',
  },
  {
    schema: 2,
    ts_us: T0 + 4_000_000,
    kind: 'approval',
    turn_id: TURN_ID,
    dur_us: 1_400_000,
    status: 'ok',
  },
]

const state = (over: Partial<InspectorState> = {}): InspectorState => ({
  epoch: 'e1',
  lastSeq: 3,
  needsRefresh: false,
  turnId: TURN_ID,
  turnMeta: turn(),
  spans,
  openSpans: [],
  live: [],
  loading: false,
  error: null,
  captureEnabled: true,
  available: true,
  scanTruncated: false,
  ...over,
})

describe('InspectorPanel 渲染冒烟', () => {
  it('renders title, turn chip, stats, filters and rows', () => {
    const model = buildInspectorModel({ turn: turn(), spans })
    const html = renderToString(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state()}
        dock="right"
        layout="wide"
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
    const text = plain(html)
    expect(text).toContain('Inspector')
    expect(text).toContain('Turn 3')
    expect(text).toContain('总耗时')
    expect(text).toContain('峰值并发')
    expect(text).toContain('慢工具 &gt;1s')
    expect(text).toContain('LLM #1')
    expect(text).toContain('Read')
    expect(text).toContain('Approval')
    // 会话副标题已移除，标题行右侧只剩停靠切换 + 关闭
    expect(html).not.toContain('会话 s-1')
    // 停靠切换按钮在 wide 下可见
    expect(html).toContain('停靠到底部')
  })

  it('renders all turns together without a turn selector', () => {
    const t4: TurnMeta = {
      turnId: 'turn-4',
      turn: 4,
      startedAtUs: T0 + 2_000_000,
      endedAtUs: T0 + 3_000_000,
      status: 'ok',
      complete: true,
      ongoing: false,
    }
    const t3 = turn()
    const model = buildInspectorModel({
      turns: [t4, t3],
      spans: [
        ...spans,
        {
          schema: 2,
          ts_us: T0 + 2_000_000,
          kind: 'llm',
          turn_id: 'turn-4',
          dur_us: 500_000,
          status: 'ok',
          attrs: { iteration: 1 },
        },
      ],
    })
    const html = renderToString(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state()}
        dock="right"
        layout="wide"
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
    expect(html).not.toContain('<select')
    expect(html).not.toContain('选择回合')
    // 多回合时标题行显示回合数量，列表行内带回合标签
    expect(plain(html)).toContain('2 个回合')
    expect(html).toContain('insp-turn-tag')
    expect(plain(html)).toContain('T3')
    expect(plain(html)).toContain('T4')
    // 两个回合的行都在列表里
    expect(model.rows.some((r) => r.turnId === 'turn-4')).toBe(true)
    expect(model.rows.some((r) => r.turnId === TURN_ID)).toBe(true)
  })

  it('hides the dock switcher on narrow sheets', () => {
    const model = buildInspectorModel({ turn: turn(), spans })
    const html = renderToString(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state()}
        dock="right"
        layout="narrow"
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
    expect(html).not.toContain('停靠到底部')
    expect(html).toContain('关闭 Inspector')
  })

  it('shows the truncated and legacy notices', () => {
    const truncatedTurn = turn({ truncated: true, droppedSpans: 7, legacy: true })
    const model = buildInspectorModel({ turn: truncatedTurn, spans })
    const html = renderToString(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state({ turnMeta: truncatedTurn })}
        dock="right"
        layout="wide"
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
    const text = plain(html)
    expect(text).toContain('数据不完整（已截断 7 条）')
    expect(text).toContain('旧格式 trace（已做兼容归一化）')
  })

  it('shows the capture-disabled notice with historical data', () => {
    const model = buildInspectorModel({ turn: turn(), spans })
    const html = renderToString(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state({ captureEnabled: false, available: true })}
        dock="right"
        layout="wide"
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
    expect(plain(html)).toContain('当前未开启采集（历史数据）')
  })

  it('renders the empty state when there is no data', () => {
    const model = buildInspectorModel({ turn: null, spans: [] })
    const html = renderToString(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state({ turnMeta: null, spans: [], available: false, captureEnabled: false })}
        dock="right"
        layout="wide"
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
    expect(plain(html)).toContain('当前未开启采集，暂无调用记录')
  })

  it('renders the error state with a retry button', () => {
    const model = buildInspectorModel({ turn: turn(), spans })
    const html = renderToString(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state({ error: '加载调用轨迹失败 (500)' })}
        dock="right"
        layout="wide"
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
    const text = plain(html)
    expect(text).toContain('加载调用轨迹失败 (500)')
    expect(text).toContain('重试')
  })
})

describe('InspectorList 渲染冒烟', () => {
  it('renders running / cancelled / failed rows with the right status classes', () => {
    const model = buildInspectorModel({
      turn: turn({ ongoing: true, complete: false, endedAtUs: undefined }),
      spans: [
        ...spans,
        {
          schema: 2,
          ts_us: T0 + 6_000_000,
          kind: 'tool',
          turn_id: TURN_ID,
          call_id: 'call_err',
          name: 'Write',
          dur_us: 10_000,
          status: 'error',
        },
      ],
      nowMs: (T0 + 8_000_000) / 1000,
    })
    const html = renderToString(
      <InspectorList
        rows={model.rows}
        selectedId={model.rows[1].id}
        onSelect={() => {}}
        timelineTotalMs={model.timelineTotalMs}
        emptyText="暂无调用记录"
      />,
    )
    expect(html).toContain('insp-row selected')
    expect(html).toContain('is-failed')
    expect(html).toContain('insp-wf-bar')
    expect(html).toContain('role="listbox"')
    expect(html).toContain('aria-selected="true"')
  })

  it('renders the empty text when there are no rows', () => {
    const html = renderToString(
      <InspectorList rows={[]} selectedId={null} onSelect={() => {}} timelineTotalMs={0} emptyText="没有匹配的记录" />,
    )
    expect(plain(html)).toContain('没有匹配的记录')
  })
})

describe('InspectorDetail 渲染冒烟', () => {
  const index = new Map([
    [toolIndexKey(TURN_ID, 'call_1'), { name: 'Read', args: '{"file_path":"a/b.go"}', content: 'line1\nline2' }],
  ])
  const model = buildInspectorModel({ turn: turn(), spans, toolIndex: index })
  const toolRow = model.rows.find((r) => r.callId === 'call_1')!

  it('renders the overview tab with phases and tabs', () => {
    const html = renderToString(
      <InspectorDetail row={toolRow} tab="overview" onTabChange={() => {}} />,
    )
    const text = plain(html)
    expect(text).toContain('概览')
    expect(text).toContain('参数')
    expect(text).toContain('结果')
    expect(html).toContain('role="tablist"')
    expect(html).toContain('aria-selected="true"')
    expect(text).toContain('耗时拆解')
    expect(text).toContain('执行')
    expect(text).toContain('附加信息')
  })

  it('renders the args tab through the shared tool views', () => {
    const html = renderToString(<InspectorDetail row={toolRow} tab="args" onTabChange={() => {}} />)
    const text = plain(html)
    expect(text).toContain('a/b.go')
    expect(html).toContain('agent-tool-section')
  })

  it('renders the result tab with the failure styling', () => {
    const html = renderToString(
      <InspectorDetail row={{ ...toolRow, status: 'error' }} tab="result" onTabChange={() => {}} />,
    )
    expect(plain(html)).toContain('line1')
  })

  it('shows the unlinked hint instead of guessing args', () => {
    const html = renderToString(
      <InspectorDetail
        row={{ ...toolRow, args: undefined, content: undefined }}
        tab="args"
        onTabChange={() => {}}
        legacyHistory
      />,
    )
    expect(plain(html)).toContain('历史记录缺少回合标识，无法关联参数')
  })

  it('renders the empty detail when nothing is selected', () => {
    const html = renderToString(<InspectorDetail row={null} tab="overview" onTabChange={() => {}} />)
    expect(plain(html)).toContain('选择一条记录查看参数、结果与耗时拆解')
  })

  it('renders a back button in sheet mode', () => {
    const html = renderToString(
      <InspectorDetail row={toolRow} tab="overview" onTabChange={() => {}} onBack={() => {}} />,
    )
    expect(html).toContain('返回列表')
  })
})

describe('unlinkedText', () => {
  it('distinguishes legacy, trimmed and unrecorded', () => {
    expect(unlinkedText(true, false, '参数')).toContain('缺少回合标识')
    expect(unlinkedText(false, true, '结果')).toContain('历史已裁剪')
    expect(unlinkedText(false, false, '参数')).toBe('未记录参数')
  })
})
