// @vitest-environment happy-dom
/**
 * 右侧停靠布局：Inspector 只停靠在右侧（与工作区文件面板一致），
 * 列表与详情都在 .insp-content 内上下排列，没有底部停靠 / 停靠切换按钮。
 */
import { afterEach, describe, expect, it } from 'vitest'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { InspectorPanel } from './InspectorPanel'
import { buildInspectorModel } from './model'
import type { LayoutMode } from './breakpoints'
import type { InspectorState } from './types'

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

function renderPanel(layout: LayoutMode) {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root.render(
      <InspectorPanel
        sessionId="s-1"
        model={model}
        state={state}
        layout={layout}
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

describe('InspectorPanel 右侧停靠布局', () => {
  it('keeps the detail stacked below the list inside .insp-content', () => {
    renderPanel('wide')
    expect(container.querySelector('.inspector > .insp-detail')).toBeNull()
    expect(container.querySelector('.insp-content > .insp-detail')).not.toBeNull()
    expect(container.querySelector('.insp-content > .insp-list-wrap')).not.toBeNull()
  })

  it('never renders a dock switcher', () => {
    renderPanel('wide')
    expect(container.querySelector('.insp-dock-seg')).toBeNull()
    expect(container.querySelector('[aria-label="停靠到底部"]')).toBeNull()
  })

  it('keeps the same structure for medium layout', () => {
    renderPanel('medium')
    expect(container.querySelector('.insp-content > .insp-detail')).not.toBeNull()
    expect(container.querySelector('.insp-dock-seg')).toBeNull()
  })

  it('renders a horizontal resizer between the list and the detail pane', () => {
    renderPanel('wide')
    const handle = container.querySelector('.insp-content > .insp-resizer-row')
    expect(handle).not.toBeNull()
    expect(handle?.getAttribute('role')).toBe('separator')
    expect(handle?.getAttribute('aria-orientation')).toBe('horizontal')
    expect(handle?.getAttribute('aria-label')).toContain('高度')
    // 列表 → 把柄 → 详情 的上下顺序
    const children = Array.from(container.querySelector('.insp-content')!.children)
    expect(children.map((el) => el.className.split(' ')[0])).toEqual([
      'insp-list-wrap',
      'insp-resizer',
      'insp-detail',
    ])
  })

  it('keeps the resizer in medium layout but drops it in the sheet detail view', () => {
    renderPanel('medium')
    expect(container.querySelector('.insp-resizer-row')).not.toBeNull()
    act(() => root.unmount())
    container.remove()
    renderPanel('narrow')
    // narrow：详情替换列表（sheet 详情），没有上下两个窗口，也就没有把柄
    expect(container.querySelector('.insp-resizer-row')).toBeNull()
  })

  it('switches between the workspace files and inspector tabs', () => {
    renderPanel('wide')
    const tabs = container.querySelectorAll<HTMLButtonElement>('[role="tab"]')
    expect(Array.from(tabs).map((b) => b.textContent)).toEqual(['Trace', '工作区文件', '定时任务'])
    // 默认 Inspector tab
    expect(container.querySelector('.insp-content')).not.toBeNull()
    expect(container.querySelector('.insp-files')).toBeNull()

    act(() => tabs[1].click())
    expect(container.querySelector('.insp-files')).not.toBeNull()
    expect(container.querySelector('.insp-content')).toBeNull()
    expect(tabs[1].getAttribute('aria-selected')).toBe('true')

    act(() => tabs[0].click())
    expect(container.querySelector('.insp-content')).not.toBeNull()
    expect(container.querySelector('.insp-files')).toBeNull()
  })
})
