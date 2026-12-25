// @vitest-environment happy-dom
/**
 * 底部停靠布局：列表在 .insp-content（grid 第 1 列），概览/参数/结果栏作为
 * .inspector 的直接子项放在右侧 grid 第 2 列；右侧停靠仍保持上下排列。
 */
import { afterEach, describe, expect, it } from 'vitest'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { InspectorPanel } from './InspectorPanel'
import { buildInspectorModel } from './model'
import type { LayoutMode } from './breakpoints'
import type { Dock, InspectorState } from './types'

;(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const TURN_ID = '8f4c2a1b9d3e4f60a1b2c3d4e5f60718'
const T0 = 1_766_660_000_000_000

const state: InspectorState = {
  epoch: 'e1',
  lastSeq: 0,
  needsRefresh: false,
  turnId: TURN_ID,
  turnMeta: {
    turnId: TURN_ID,
    turn: 1,
    startedAtUs: T0,
    endedAtUs: T0 + 1_000_000,
    status: 'ok',
    complete: true,
    ongoing: false,
  },
  spans: [],
  openSpans: [],
  live: [],
  loading: false,
  error: null,
  captureEnabled: true,
  available: true,
  scanTruncated: false,
}

const model = buildInspectorModel({ turn: state.turnMeta, spans: [] })

let container: HTMLDivElement
let root: Root

function renderPanel(dock: Dock, layout: LayoutMode) {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root.render(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state}
        dock={dock}
        layout={layout}
        onDockChange={() => {}}
        onClose={() => {}}
        onRetry={() => {}}
      />,
    )
  })
}

afterEach(() => {
  act(() => root?.unmount())
  container?.remove()
})

describe('InspectorPanel 底部停靠布局', () => {
  it('puts the detail column as a direct grid child on the right for wide bottom dock', () => {
    renderPanel('bottom', 'wide')
    expect(container.querySelector('.inspector > .insp-detail')).not.toBeNull()
    expect(container.querySelector('.insp-content > .insp-detail')).toBeNull()
    expect(container.querySelector('.insp-content > .insp-list-wrap')).not.toBeNull()
  })

  it('keeps the detail column on the right for medium bottom dock too', () => {
    renderPanel('bottom', 'medium')
    expect(container.querySelector('.inspector > .insp-detail')).not.toBeNull()
    expect(container.querySelector('.insp-content > .insp-detail')).toBeNull()
  })

  it('keeps detail stacked below the list for right dock', () => {
    renderPanel('right', 'wide')
    expect(container.querySelector('.inspector > .insp-detail')).toBeNull()
    expect(container.querySelector('.insp-content > .insp-detail')).not.toBeNull()
  })
})
