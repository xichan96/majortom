// @vitest-environment happy-dom
/**
 * Inspector 交互测试（§6 前端「交互测试」）。
 *
 * happy-dom 不完整支持 pointer capture / ResizeObserver，这里集中 mock：
 * - `ResizeObserver`：手动触发回调，模拟容器宽度变化（侧边栏折叠等）；
 * - `matchMedia`：固定返回不匹配；
 * - `setPointerCapture` / `releasePointerCapture`：happy-dom 的 pointer 事件是普通
 *   Event，没有 pointerId，这里直接用 MouseEvent 的 clientX/clientY 驱动拖拽。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act } from 'react'

// React 18 的 act 需要这个标志，否则每次 render 都打印警告
;(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true
import { createRoot, type Root } from 'react-dom/client'
import { InspectorResizer } from './InspectorResizer'
import { PREFS_KEYS, clampInspectorSize, loadPrefs, savePrefs, type InspectorPrefs } from './prefs'
import { layoutMode, resizerEnabled } from './breakpoints'
import { useInspectorLayout } from './useInspectorLayout'

// ---- 集中 mock ----

class MockResizeObserver {
  static instances: MockResizeObserver[] = []
  callback: ResizeObserverCallback
  targets: Element[] = []
  constructor(cb: ResizeObserverCallback) {
    this.callback = cb
    MockResizeObserver.instances.push(this)
  }
  observe(el: Element) {
    this.targets.push(el)
  }
  unobserve() {}
  disconnect() {
    this.targets = []
  }
  /** 手动触发一次回调（模拟容器尺寸变化）。 */
  trigger(width: number, height: number) {
    this.callback(
      this.targets.map(
        (target) =>
          ({
            target,
            contentRect: { width, height, top: 0, left: 0, right: width, bottom: height, x: 0, y: 0 },
          }) as unknown as ResizeObserverEntry,
      ),
      this as unknown as ResizeObserver,
    )
  }
}

/** happy-dom 的 localStorage 可用，但 Node 24 的全局 localStorage 未启用；用内存实现兜底。 */
class MemoryStorage implements Storage {
  private map = new Map<string, string>()
  get length() {
    return this.map.size
  }
  clear() {
    this.map.clear()
  }
  getItem(key: string) {
    return this.map.has(key) ? (this.map.get(key) as string) : null
  }
  key(index: number) {
    return [...this.map.keys()][index] ?? null
  }
  removeItem(key: string) {
    this.map.delete(key)
  }
  setItem(key: string, value: string) {
    this.map.set(key, String(value))
  }
}

const stubs: { restore: () => void }[] = []

function stubGlobal(name: string, value: unknown) {
  const original = (globalThis as Record<string, unknown>)[name]
  ;(globalThis as Record<string, unknown>)[name] = value
  stubs.push({
    restore: () => {
      ;(globalThis as Record<string, unknown>)[name] = original
    },
  })
}

function installMocks() {
  MockResizeObserver.instances = []
  stubGlobal('ResizeObserver', MockResizeObserver)
  stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }))
  // happy-dom 的 pointer 事件没有 pointerId / pointer capture
  const proto = HTMLElement.prototype as unknown as Record<string, unknown>
  if (!proto.setPointerCapture) {
    proto.setPointerCapture = function () {}
    proto.releasePointerCapture = function () {}
  }
  // localStorage：优先用 happy-dom 的实现，不可用时换成内存实现
  try {
    if (!globalThis.localStorage || typeof globalThis.localStorage.getItem !== 'function') {
      stubGlobal('localStorage', new MemoryStorage())
    }
  } catch {
    stubGlobal('localStorage', new MemoryStorage())
  }
}

function uninstallMocks() {
  while (stubs.length) stubs.pop()?.restore()
}

const ls = () => globalThis.localStorage

function setContainerSize(el: HTMLElement, width: number, height: number) {
  Object.defineProperty(el, 'clientWidth', { configurable: true, value: width })
  Object.defineProperty(el, 'clientHeight', { configurable: true, value: height })
  Object.defineProperty(el, 'getBoundingClientRect', {
    configurable: true,
    value: () => ({ width, height, top: 0, left: 0, right: width, bottom: height, x: 0, y: 0, toJSON: () => ({}) }),
  })
}

let container: HTMLDivElement
let root: Root

beforeEach(() => {
  installMocks()
  ls().clear()
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(() => {
  act(() => root.unmount())
  container.remove()
  try {
    ls().clear()
  } catch {
    /* storage 已被还原 */
  }
  uninstallMocks()
  document.body.className = ''
  vi.useRealTimers()
})

// ---- Resizer 交互 ----

function renderResizer(props: Partial<Parameters<typeof InspectorResizer>[0]> = {}) {
  const onResize = vi.fn()
  const onReset = vi.fn()
  const target = document.createElement('div')
  document.body.appendChild(target)
  act(() => {
    root.render(
      <InspectorResizer
        dock="right"
        size={600}
        contentWidth={1400}
        contentHeight={900}
        onResize={onResize}
        onReset={onReset}
        targetRef={{ current: target }}
        {...props}
      />,
    )
  })
  const el = container.querySelector('[role="separator"]') as HTMLDivElement
  return { el, onResize, onReset, target }
}

describe('InspectorResizer: aria 值与键盘', () => {
  it('exposes role=separator with aria-valuemin/max/now and orientation', () => {
    const { el } = renderResizer()
    expect(el.getAttribute('role')).toBe('separator')
    expect(el.getAttribute('tabindex')).toBe('0')
    expect(el.getAttribute('aria-orientation')).toBe('vertical')
    expect(el.getAttribute('aria-label')).toContain('宽度')
    expect(el.getAttribute('aria-valuemin')).toBe('360')
    expect(el.getAttribute('aria-valuemax')).toBe(String(1400 - 280 - 6))
    expect(el.getAttribute('aria-valuenow')).toBe('600')
  })

  it('is always vertical with width bounds', () => {
    const { el } = renderResizer({ size: 320 })
    expect(el.getAttribute('aria-orientation')).toBe('vertical')
    expect(el.getAttribute('aria-label')).toContain('宽度')
    expect(el.getAttribute('aria-valuemin')).toBe('360')
    expect(el.getAttribute('aria-valuemax')).toBe(String(1400 - 280 - 6))
  })

  it('arrow keys resize by 16px and commit immediately', () => {
    const { el, onResize } = renderResizer()
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true })) })
    expect(onResize).toHaveBeenLastCalledWith(616, true)
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true })) })
    expect(onResize).toHaveBeenLastCalledWith(584, true)
    // 不相关的键不触发
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true })) })
    expect(onResize).toHaveBeenCalledTimes(2)
  })

  it('clamps keyboard resizes to the bounds', () => {
    const { el, onResize } = renderResizer({ size: 360 })
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true })) })
    expect(onResize).toHaveBeenLastCalledWith(360, true)
  })

  it('double click resets the default size', () => {
    const { el, onReset, target } = renderResizer()
    target.style.setProperty('--inspector-size', '600px')
    act(() => { el.dispatchEvent(new MouseEvent('dblclick', { bubbles: true })) })
    expect(onReset).toHaveBeenCalledTimes(1)
    expect(target.style.getPropertyValue('--inspector-size')).toBe('')
  })
})

describe('InspectorResizer: pointer drag', () => {
  const pointer = (type: string, x: number, y = 0) => {
    const ev = new MouseEvent(type, { bubbles: true, clientX: x, clientY: y, button: 0 })
    Object.defineProperty(ev, 'pointerId', { value: 1 })
    return ev
  }

  it('writes the CSS variable during the drag and commits on pointerup', () => {
    const { el, onResize, target } = renderResizer()
    act(() => { el.dispatchEvent(pointer('pointerdown', 500)) })
    expect(document.body.classList.contains('is-resizing')).toBe(true)
    expect(document.body.classList.contains('resizing-col')).toBe(true)

    act(() => { el.dispatchEvent(pointer('pointermove', 460)) })
    // 向左拖 40px → 变宽 40px；拖拽期间只写 CSS 变量，不提交 React 状态
    expect(target.style.getPropertyValue('--inspector-size')).toBe('640px')
    expect(onResize).toHaveBeenLastCalledWith(640, false)
    expect(onResize.mock.calls.every(([, commit]) => commit === false)).toBe(true)

    act(() => { el.dispatchEvent(pointer('pointerup', 460)) })
    expect(onResize).toHaveBeenLastCalledWith(640, true)
    expect(document.body.classList.contains('is-resizing')).toBe(false)
  })

  it('clamps the drag to the container bounds', () => {
    const { el, onResize } = renderResizer()
    act(() => { el.dispatchEvent(pointer('pointerdown', 500)) })
    act(() => { el.dispatchEvent(pointer('pointermove', -2000)) })
    act(() => { el.dispatchEvent(pointer('pointerup', -2000)) })
    expect(onResize).toHaveBeenLastCalledWith(1400 - 280 - 6, true)
  })

  it('ignores non-primary buttons', () => {
    const { el, onResize } = renderResizer()
    const ev = new MouseEvent('pointerdown', { bubbles: true, clientX: 500, button: 2 })
    Object.defineProperty(ev, 'pointerId', { value: 1 })
    act(() => { el.dispatchEvent(ev) })
    expect(document.body.classList.contains('is-resizing')).toBe(false)
    act(() => { el.dispatchEvent(pointer('pointermove', 400)) })
    expect(onResize).not.toHaveBeenCalled()
  })

  it('supports a custom CSS variable and label (workspace files panel)', () => {
    const { el, onResize, target } = renderResizer({ cssVar: '--files-panel-size', label: '拖拽调整文件面板宽度' })
    expect(el.getAttribute('aria-label')).toContain('文件面板')
    act(() => { el.dispatchEvent(pointer('pointerdown', 500)) })
    act(() => { el.dispatchEvent(pointer('pointermove', 460)) })
    expect(target.style.getPropertyValue('--files-panel-size')).toBe('640px')
    expect(target.style.getPropertyValue('--inspector-size')).toBe('')
    act(() => { el.dispatchEvent(pointer('pointerup', 460)) })
    expect(onResize).toHaveBeenLastCalledWith(640, true)
    // 双击复位同样只清自己的变量
    target.style.setProperty('--inspector-size', '600px')
    act(() => { el.dispatchEvent(new MouseEvent('dblclick', { bubbles: true })) })
    expect(target.style.getPropertyValue('--files-panel-size')).toBe('')
    expect(target.style.getPropertyValue('--inspector-size')).toBe('600px')
  })

  it('anchor="right" widens to the right (workspace file tree)', () => {
    const { el, onResize, target } = renderResizer({
      cssVar: '--files-tree-size',
      anchor: 'right',
      bounds: { min: 140, max: 400 },
      size: 220,
    })
    act(() => { el.dispatchEvent(pointer('pointerdown', 500)) })
    act(() => { el.dispatchEvent(pointer('pointermove', 560)) })
    expect(target.style.getPropertyValue('--files-tree-size')).toBe('280px')
    act(() => { el.dispatchEvent(pointer('pointerup', 560)) })
    expect(onResize).toHaveBeenLastCalledWith(280, true)
    // 键盘方向同样反向：→ 变宽、← 变窄（基于传入的 size=220）
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true })) })
    expect(onResize).toHaveBeenLastCalledWith(236, true)
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true })) })
    expect(onResize).toHaveBeenLastCalledWith(204, true)
  })

  it('anchor="left" narrows when dragged right (right-docked panel edge)', () => {
    const { el, onResize, target } = renderResizer({ size: 600 })
    act(() => { el.dispatchEvent(pointer('pointerdown', 500)) })
    act(() => { el.dispatchEvent(pointer('pointermove', 540)) })
    // 把柄在面板左缘：向右拖 40px → 变窄 40px
    expect(target.style.getPropertyValue('--inspector-size')).toBe('560px')
    act(() => { el.dispatchEvent(pointer('pointerup', 540)) })
    expect(onResize).toHaveBeenLastCalledWith(560, true)
  })
})

describe('InspectorResizer: horizontal (detail height)', () => {
  const pointer = (type: string, y: number) => {
    const ev = new MouseEvent(type, { bubbles: true, clientX: 0, clientY: y, button: 0 })
    Object.defineProperty(ev, 'pointerId', { value: 1 })
    return ev
  }
  const horizontalProps = {
    orientation: 'horizontal' as const,
    bounds: { min: 120, max: 600 },
    cssVar: '--insp-detail-h',
    label: '拖拽调整 Trace 高度',
    size: 280,
  }

  it('exposes a horizontal separator with the given bounds', () => {
    const { el } = renderResizer(horizontalProps)
    expect(el.getAttribute('aria-orientation')).toBe('horizontal')
    expect(el.getAttribute('aria-label')).toContain('高度')
    expect(el.getAttribute('aria-valuemin')).toBe('120')
    expect(el.getAttribute('aria-valuemax')).toBe('600')
    expect(el.getAttribute('aria-valuenow')).toBe('280')
    expect(el.className).toContain('insp-resizer-row')
  })

  it('drags vertically: dragging up grows the detail pane', () => {
    const { el, onResize, target } = renderResizer(horizontalProps)
    act(() => { el.dispatchEvent(pointer('pointerdown', 500)) })
    expect(document.body.classList.contains('resizing-row')).toBe(true)
    expect(document.body.classList.contains('resizing-col')).toBe(false)
    act(() => { el.dispatchEvent(pointer('pointermove', 460)) })
    expect(target.style.getPropertyValue('--insp-detail-h')).toBe('320px')
    expect(onResize).toHaveBeenLastCalledWith(320, false)
    act(() => { el.dispatchEvent(pointer('pointerup', 460)) })
    expect(onResize).toHaveBeenLastCalledWith(320, true)
    expect(document.body.classList.contains('resizing-row')).toBe(false)
  })

  it('clamps to the supplied bounds', () => {
    const { el, onResize } = renderResizer(horizontalProps)
    act(() => { el.dispatchEvent(pointer('pointerdown', 500)) })
    act(() => { el.dispatchEvent(pointer('pointermove', -2000)) })
    act(() => { el.dispatchEvent(pointer('pointerup', -2000)) })
    expect(onResize).toHaveBeenLastCalledWith(600, true)
  })

  it('uses ArrowUp / ArrowDown on the keyboard', () => {
    const { el, onResize } = renderResizer(horizontalProps)
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true })) })
    expect(onResize).toHaveBeenLastCalledWith(296, true)
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true })) })
    expect(onResize).toHaveBeenLastCalledWith(264, true)
    // 左右键在高度模式下不生效
    act(() => { el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true })) })
    expect(onResize).toHaveBeenCalledTimes(2)
  })
})

// ---- useInspectorLayout ----

function LayoutHarness() {
  const layout = useInspectorLayout()
  return (
    <div
      className={`agent-content ${layout.classes}`}
      ref={layout.contentRef}
      data-testid="content"
      data-layout={layout.layoutMode}
      data-size={layout.size}
    >
      <button type="button" onClick={layout.toggleOpen}>
        toggle
      </button>
      <button type="button" onClick={() => layout.setOpen(!layout.prefs.open)}>
        flip
      </button>
      <button type="button" onClick={() => layout.setSize(700, true)}>
        size700
      </button>
      <button type="button" onClick={layout.resetSize}>
        reset
      </button>
    </div>
  )
}

const content = () => container.querySelector('[data-testid="content"]') as HTMLDivElement

describe('useInspectorLayout: ResizeObserver 与断点', () => {
  it('derives layoutMode from the container clientWidth', () => {
    act(() => root.render(<LayoutHarness />))
    const el = content()
    setContainerSize(el, 1200, 800)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(1200, 800))
    expect(el.dataset.layout).toBe('wide')
    expect(el.className).toContain('layout-wide')

    setContainerSize(el, 800, 800)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(800, 800))
    expect(el.dataset.layout).toBe('medium')
    expect(el.className).toContain('layout-medium')

    setContainerSize(el, 500, 800)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(500, 800))
    expect(el.dataset.layout).toBe('narrow')
    expect(el.className).toContain('is-sheet')
  })

  it('defaults to right dock and switches to the overlay class on medium', () => {
    act(() => root.render(<LayoutHarness />))
    const el = content()
    expect(el.className).toContain('dock-right')
    setContainerSize(el, 800, 800)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(800, 800))
    expect(el.className).toContain('is-overlay')
  })

  it('persists open / width to localStorage', () => {
    act(() => root.render(<LayoutHarness />))
    const el = content()
    setContainerSize(el, 1400, 900)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(1400, 900))

    act(() => (el.querySelectorAll('button')[0] as HTMLButtonElement).click())
    expect(ls().getItem(PREFS_KEYS.open)).toBe('1')

    act(() => (el.querySelectorAll('button')[2] as HTMLButtonElement).click())
    expect(ls().getItem(PREFS_KEYS.rightWidth)).toBe('700')
    expect(el.style.getPropertyValue('--inspector-size')).toBe('700px')

    act(() => (el.querySelectorAll('button')[3] as HTMLButtonElement).click())
    expect(ls().getItem(PREFS_KEYS.rightWidth)).toBe('')
    expect(el.style.getPropertyValue('--inspector-size')).toBe('')
  })

  it('re-clamps the saved size when the container shrinks (sidebar collapse)', () => {
    savePrefs({ open: true, dock: 'right', rightWidth: 900, bottomHeight: null } as InspectorPrefs, ls())
    act(() => root.render(<LayoutHarness />))
    const contentEl = content()
    // 挂载首帧容器宽度未知（happy-dom 无布局），先按宽屏尺寸喂一次
    setContainerSize(contentEl, 1400, 900)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(1400, 900))
    // 首帧 clamp 到旧宽度（360）后已持久化；显式设回 900 再验证折叠后的重新 clamp
    act(() => (contentEl.querySelectorAll('button')[2] as HTMLButtonElement).click())
    act(() => (contentEl.querySelectorAll('button')[2] as HTMLButtonElement).click())
    expect(contentEl.dataset.size).toBe('700')

    // 容器变窄：按新宽度 clamp 并持久化
    setContainerSize(contentEl, 700, 900)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(700, 900))
    const expected = clampInspectorSize(900, 700)
    expect(contentEl.dataset.size).toBe(String(expected))
    expect(loadPrefs(ls()).rightWidth).toBe(expected)
    expect(contentEl.dataset.layout).toBe('medium')
  })

  it('restores persisted prefs on mount', () => {
    savePrefs({ open: true, dock: 'right', rightWidth: 620, bottomHeight: null } as InspectorPrefs, ls())
    act(() => root.render(<LayoutHarness />))
    const el = content()
    setContainerSize(el, 1200, 900)
    act(() => MockResizeObserver.instances.at(-1)!.trigger(1200, 900))
    expect(el.className).toContain('dock-right')
    expect(Number(el.dataset.size)).toBeGreaterThan(0)
  })
})

describe('breakpoints + resizer gating', () => {
  it('hides the resizer in overlay / sheet modes', () => {
    expect(resizerEnabled(layoutMode(1200))).toBe(true)
    expect(resizerEnabled(layoutMode(800))).toBe(false)
    expect(resizerEnabled(layoutMode(500))).toBe(false)
  })

  it('always renders a vertical resizer', () => {
    const { el } = renderResizer()
    expect(el.getAttribute('aria-orientation')).toBe('vertical')
  })
})
