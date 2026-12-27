import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import {
  InspectorList,
  LIST_ROW_HEIGHT,
  VIRTUAL_THRESHOLD,
  virtualRange,
} from './InspectorList'
import type { InspectorRow } from './types'

const row = (i: number): InspectorRow => ({
  id: `t:tool:c${i}`,
  turnId: 't',
  turnLabel: 'T',
  turnIndex: 0,
  kind: 'tool',
  name: 'Read',
  target: `file-${i}.go`,
  startMs: i * 10,
  durationMs: 5,
  sizeLabel: '1 B',
  status: 'ok',
  callId: `c${i}`,
  phases: [],
})

describe('InspectorList 窗口化渲染', () => {
  it('virtualRange returns the full range for small lists', () => {
    expect(virtualRange(VIRTUAL_THRESHOLD, 0, 400)).toEqual({ start: 0, end: VIRTUAL_THRESHOLD })
  })

  it('virtualRange windows large lists with overscan', () => {
    const total = 500
    const atTop = virtualRange(total, 0, 400)
    expect(atTop.start).toBe(0)
    expect(atTop.end).toBe(Math.ceil(400 / LIST_ROW_HEIGHT) + 8)
    const scrolled = virtualRange(total, 3300, 400)
    expect(scrolled.start).toBe(Math.floor(3300 / LIST_ROW_HEIGHT) - 8)
    expect(scrolled.end).toBeLessThan(total)
    expect(scrolled.end).toBeGreaterThan(scrolled.start)
    const nearEnd = virtualRange(total, total * LIST_ROW_HEIGHT, 400)
    expect(nearEnd.end).toBe(total)
  })

  it('renders only a window of rows when the list is large', () => {
    const rows = Array.from({ length: 300 }, (_, i) => row(i))
    const html = renderToString(
      <InspectorList rows={rows} selectedId={null} onSelect={() => {}} timelineTotalMs={5000} emptyText="empty" />,
    )
    const rendered = html.split('data-row-id=').length - 1
    expect(rendered).toBeLessThan(60)
    expect(rendered).toBeGreaterThan(0)
  })

  it('renders all rows for small lists', () => {
    const rows = Array.from({ length: 5 }, (_, i) => row(i))
    const html = renderToString(
      <InspectorList rows={rows} selectedId={null} onSelect={() => {}} timelineTotalMs={5000} emptyText="empty" />,
    )
    expect(html.split('data-row-id=').length - 1).toBe(5)
  })
})
