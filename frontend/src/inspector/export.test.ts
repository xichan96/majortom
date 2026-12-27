import { describe, expect, it } from 'vitest'
import {
  buildInspectorExport,
  downloadTextFile,
  exportFilename,
  inspectorExportJSON,
  inspectorExportMarkdown,
} from './export'
import type { InspectorModel, InspectorRow, InspectorState, InspectorSpan } from './types'

const TURN_ID = '8f4c2a1b9d3e4f60a1b2c3d4e5f60718'
const OTHER_TURN = 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'
const T0 = 1_766_660_000_000_000

const row = (over: Partial<InspectorRow> = {}): InspectorRow => ({
  id: `${TURN_ID}:tool:call_1`,
  turnId: TURN_ID,
  turnLabel: 'T3',
  turnIndex: 0,
  kind: 'tool',
  name: 'Read',
  target: 'internal/app/x.go',
  startMs: 3900,
  durationMs: 42,
  sizeLabel: '2.1 KB',
  status: 'ok',
  callId: 'call_1',
  args: '{"file_path":"internal/app/x.go"}',
  content: 'line1\nline2',
  phases: [{ label: '执行', ms: 38, tone: 'mint' }],
  authoritative: true,
  ...over,
})

const span = (over: Partial<InspectorSpan> = {}): InspectorSpan => ({
  schema: 2,
  ts_us: T0 + 3_900_000,
  kind: 'tool',
  turn_id: TURN_ID,
  call_id: 'call_1',
  name: 'Read',
  dur_us: 42_000,
  status: 'ok',
  ...over,
})

const state = (over: Partial<InspectorState> = {}): InspectorState => ({
  epoch: 'e1',
  lastSeq: 2,
  needsRefresh: false,
  turnId: TURN_ID,
  turnMeta: {
    turnId: TURN_ID,
    turn: 3,
    startedAtUs: T0,
    endedAtUs: T0 + 30_700_000,
    status: 'ok',
    complete: true,
    ongoing: false,
    summary: { wall_us: 30_700_000 },
  },
  spans: [span(), span({ turn_id: OTHER_TURN, call_id: 'call_old' })],
  openSpans: [span({ kind: 'tool', call_id: 'call_open', status: 'running', dur_us: undefined })],
  live: [
    { turnId: TURN_ID, kind: 'tool', key: 'call_1', name: 'Read', tsUs: T0 + 3_900_000, status: 'ok' },
    { turnId: OTHER_TURN, kind: 'tool', key: 'call_old', name: 'Old', tsUs: T0, status: 'ok' },
  ],
  loading: false,
  error: null,
  captureEnabled: true,
  available: true,
  scanTruncated: false,
  ...over,
})

const model = (over: Partial<InspectorModel> = {}): InspectorModel => ({
  rows: [row(), row({ id: `${TURN_ID}:llm:1`, kind: 'llm', name: 'LLM #1', target: '', callId: undefined, args: undefined, content: undefined, phases: [] })],
  stats: { totalMs: 30_700, llmMs: 17_000, toolMs: 4750, approvalMs: 1400, failed: 0, peakConcurrency: 2, tokens: 0, promptTokens: 0, completionTokens: 0 },
  timelineTotalMs: 30_700,
  truncated: false,
  legacy: false,
  ...over,
})

describe('Inspector 导出数据', () => {
  it('builds a self-contained export for the current turn only', () => {
    const now = new Date('2026-12-25T13:27:46.000Z')
    const data = buildInspectorExport({ sessionId: 's-1', state: state(), model: model(), now })
    expect(data.format).toBe('majortom.inspector.export')
    expect(data.version).toBe(1)
    expect(data.exported_at).toBe('2026-12-25T13:27:46.000Z')
    expect(data.session_id).toBe('s-1')
    expect(data.turn?.turnId).toBe(TURN_ID)
    expect(data.rows).toHaveLength(2)
    expect(data.spans).toHaveLength(1)
    expect(data.spans[0].call_id).toBe('call_1')
    expect(data.open_spans).toHaveLength(1)
    expect(data.live).toHaveLength(1)
    expect(data.live[0].key).toBe('call_1')
    expect(data.stats.peakConcurrency).toBe(2)
  })

  it('serialises JSON with format header and trailing newline', () => {
    const data = buildInspectorExport({ sessionId: 's-1', state: state(), model: model() })
    const json = inspectorExportJSON(data)
    expect(json.endsWith('\n')).toBe(true)
    const parsed = JSON.parse(json) as typeof data
    expect(parsed.session_id).toBe('s-1')
    expect(parsed.rows[0].args).toBe('{"file_path":"internal/app/x.go"}')
    expect(parsed.spans[0].call_id).toBe('call_1')
  })

  it('renders Markdown with stats, escaped table cells and code fences', () => {
    const data = buildInspectorExport({
      sessionId: 's-1',
      state: state(),
      model: model({
        rows: [
          row({
            target: 'a|b\nline',
            content: '```js\nconsole.log(1)\n```',
          }),
        ],
      }),
      now: new Date('2026-12-25T13:27:46.000Z'),
    })
    const md = inspectorExportMarkdown(data)
    expect(md).toContain('# majortom Trace 导出')
    expect(md).toContain('会话：`s-1`')
    expect(md).toContain('Turn 3')
    expect(md).toContain('峰值并发')
    expect(md).toContain('| 1 | 工具 | Read | a\\|b line | 成功 | 42ms |')
    expect(md).toContain('**参数**')
    expect(md).toContain('```json')
    // 内容里已有三反引号时用更长的 fence
    expect(md).toContain('````text')
    expect(md).toContain('console.log(1)')
  })

  it('mentions legacy / truncated notices in Markdown', () => {
    const data = buildInspectorExport({
      sessionId: 's-1',
      state: state({ scanTruncated: true }),
      model: model({ legacy: true, truncated: true }),
    })
    const md = inspectorExportMarkdown(data)
    expect(md).toContain('旧格式 trace')
    expect(md).toContain('数据已截断')
    expect(md).toContain('会话扫描已截断')
  })

  it('builds safe, sortable filenames', () => {
    const now = new Date('2026-12-25T13:27:46.000Z')
    expect(exportFilename('s/1 a', 3, 'json', now)).toBe(
      'majortom-inspector-s_1_a-turn-3-20261225T132746Z.json',
    )
    expect(exportFilename('', undefined, 'md', now)).toBe(
      'majortom-inspector-session-current-20261225T132746Z.md',
    )
  })

  it('download helper is a safe no-op without DOM (Node)', () => {
    expect(() => downloadTextFile('a.json', '{}', 'application/json')).not.toThrow()
  })
})
