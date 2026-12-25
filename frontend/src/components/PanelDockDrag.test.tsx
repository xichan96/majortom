// @vitest-environment happy-dom
/**
 * 面板拖动换位测试。
 *
 * 拖动标题栏把整个面板在右侧 / 底部停靠之间换位；交互元素上的按下不启动拖动。
 * happy-dom 无真实布局，这里给 `.agent-content` 桩一个 1000x800 的矩形。
 */
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, useState } from 'react'

;(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true
import { createRoot, type Root } from 'react-dom/client'
import { dockForPoint, usePanelDockDrag } from './PanelDockDrag'
import type { Dock } from '../inspector/types'

const CONTAINER = { left: 0, top: 0, width: 1000, height: 800 }

function Harness({ initial = 'right' as Dock }: { initial?: Dock }) {
  const [dock, setDock] = useState<Dock>(initial)
  const drag = usePanelDockDrag({ dock, enabled: true, onDockChange: setDock })
  return (
    <div className="agent-content" data-testid="container">
      <div
        className="insp-head"
        data-testid="head"
        onPointerDown={drag.onPointerDown}
        onPointerMove={drag.onPointerMove}
        onPointerUp={drag.onPointerUp}
        onPointerCancel={drag.onPointerCancel}
      >
        <span data-testid="title">Inspector</span>
        <button type="button" data-testid="close">
          x
        </button>
      </div>
      <span data-testid="dock">{dock}</span>
      <span data-testid="drop">{drag.dropDock ?? ''}</span>
    </div>
  )
}

let container: HTMLDivElement
let root: Root

function pointer(type: string, x: number, y: number) {
  const ev = new MouseEvent(type, { bubbles: true, clientX: x, clientY: y, button: 0 })
  Object.defineProperty(ev, 'pointerId', { value: 1 })
  return ev
}

beforeEach(() => {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(() => {
  act(() => root.unmount())
  container.remove()
  document.body.className = ''
})

function stubContainer() {
  const el = container.querySelector('[data-testid="container"]') as HTMLElement
  el.getBoundingClientRect = () =>
    ({
      ...CONTAINER,
      right: CONTAINER.left + CONTAINER.width,
      bottom: CONTAINER.top + CONTAINER.height,
      x: CONTAINER.left,
      y: CONTAINER.top,
      toJSON: () => ({}),
    }) as DOMRect
  return el
}

describe('dockForPoint', () => {
  const rect = { left: 0, top: 0, width: 1000, height: 800 } as DOMRect

  it('treats the lower part of the container as bottom dock', () => {
    expect(dockForPoint(rect, 500, 700)).toBe('bottom')
  })

  it('treats the upper part as right dock', () => {
    expect(dockForPoint(rect, 500, 100)).toBe('right')
    expect(dockForPoint(rect, 900, 200)).toBe('right')
  })
})

describe('usePanelDockDrag', () => {
  it('switches to bottom dock when the panel is dragged to the lower area', () => {
    act(() => root.render(<Harness />))
    const el = stubContainer()
    const head = container.querySelector('[data-testid="head"]') as HTMLElement
    const title = container.querySelector('[data-testid="title"]') as HTMLElement

    act(() => title.dispatchEvent(pointer('pointerdown', 900, 100)))
    // 未超过阈值不进入拖拽
    act(() => head.dispatchEvent(pointer('pointermove', 902, 101)))
    expect(document.body.classList.contains('is-dragging-panel')).toBe(false)

    act(() => head.dispatchEvent(pointer('pointermove', 500, 700)))
    expect(document.body.classList.contains('is-dragging-panel')).toBe(true)
    expect(el).toBeTruthy()
    expect(container.querySelector('[data-testid="drop"]')!.textContent).toBe('bottom')

    act(() => head.dispatchEvent(pointer('pointerup', 500, 700)))
    expect(container.querySelector('[data-testid="dock"]')!.textContent).toBe('bottom')
    expect(document.body.classList.contains('is-dragging-panel')).toBe(false)
  })

  it('does not start a drag from a button in the header', () => {
    act(() => root.render(<Harness />))
    stubContainer()
    const head = container.querySelector('[data-testid="head"]') as HTMLElement
    const close = container.querySelector('[data-testid="close"]') as HTMLElement

    act(() => close.dispatchEvent(pointer('pointerdown', 900, 100)))
    act(() => head.dispatchEvent(pointer('pointermove', 500, 700)))
    expect(document.body.classList.contains('is-dragging-panel')).toBe(false)
    expect(container.querySelector('[data-testid="dock"]')!.textContent).toBe('right')
  })

  it('keeps the dock when dropped on the same area', () => {
    act(() => root.render(<Harness />))
    stubContainer()
    const head = container.querySelector('[data-testid="head"]') as HTMLElement
    const title = container.querySelector('[data-testid="title"]') as HTMLElement

    act(() => title.dispatchEvent(pointer('pointerdown', 900, 100)))
    act(() => head.dispatchEvent(pointer('pointermove', 800, 200)))
    act(() => head.dispatchEvent(pointer('pointerup', 800, 200)))
    expect(container.querySelector('[data-testid="dock"]')!.textContent).toBe('right')
  })
})
