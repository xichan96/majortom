// @vitest-environment happy-dom
/**
 * 工作区文件面板：文件树把柄的拖拽方向。
 *
 * 把柄夹在「文件树（左）→ 把柄 → 详情（右）」之间，位于文件树的右缘：
 * 向右拖文件树变宽、向左拖变窄，把柄跟着鼠标走。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { WorkspaceFilesPanel } from './WorkspaceFilesPanel'

;(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

// 目录列表请求：返回空目录即可（本测试只关心把柄）。
vi.mock('../../api', () => ({
  fetchFileList: () => Promise.resolve({ entries: [] }),
  fetchFileContent: () => Promise.resolve({ name: 'a.txt', path: 'a.txt', size: 0, content: '' }),
}))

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

class MockResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

/** happy-dom 下 Node 的全局 localStorage 可能未启用，用内存实现兜底。 */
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
    this.map.set(key, value)
  }
}

let container: HTMLDivElement
let root: Root

beforeEach(() => {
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
  const proto = HTMLElement.prototype as unknown as Record<string, unknown>
  if (!proto.setPointerCapture) {
    proto.setPointerCapture = function () {}
    proto.releasePointerCapture = function () {}
  }
  try {
    if (!globalThis.localStorage || typeof globalThis.localStorage.getItem !== 'function') {
      stubGlobal('localStorage', new MemoryStorage())
    }
  } catch {
    stubGlobal('localStorage', new MemoryStorage())
  }
  try {
    globalThis.localStorage.clear()
  } catch {
    /* ignore */
  }
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
})

afterEach(() => {
  act(() => root.unmount())
  container.remove()
  while (stubs.length) stubs.pop()?.restore()
  document.body.className = ''
})

function pointer(type: string, x: number) {
  const ev = new MouseEvent(type, { bubbles: true, clientX: x, clientY: 0, button: 0 })
  Object.defineProperty(ev, 'pointerId', { value: 1 })
  return ev
}

describe('WorkspaceFilesPanel: 文件树把柄拖拽方向', () => {
  it('向右拖文件树变宽、向左拖变窄（把柄跟着鼠标走）', () => {
    act(() => {
      root.render(
        <WorkspaceFilesPanel layoutMode="wide" contentWidth={1400} contentHeight={900} embedded />,
      )
    })
    const body = container.querySelector('.files-panel-body') as HTMLDivElement
    expect(body).not.toBeNull()
    // 面板宽度测量值：决定文件树宽度的上下界
    Object.defineProperty(body, 'clientWidth', { configurable: true, value: 520 })

    const handle = body.querySelector('[role="separator"]') as HTMLDivElement
    expect(handle).not.toBeNull()
    expect(handle.getAttribute('aria-label')).toContain('文件树')

    // 把柄跟随鼠标：从按下点 500 向右 60px → 280px，向左 40px → 240px
    // （拖拽基准是按下时的宽度 220，不是上一次 move 的结果）
    act(() => { handle.dispatchEvent(pointer('pointerdown', 500)) })
    act(() => { handle.dispatchEvent(pointer('pointermove', 560)) })
    expect(body.style.getPropertyValue('--files-tree-size')).toBe('280px')

    act(() => { handle.dispatchEvent(pointer('pointermove', 460)) })
    expect(body.style.getPropertyValue('--files-tree-size')).toBe('180px')

    act(() => { handle.dispatchEvent(pointer('pointerup', 460)) })
    expect(body.style.getPropertyValue('--files-tree-size')).toBe('180px')
    expect(globalThis.localStorage.getItem('majortom_files_tree_width')).toBe('180')
  })
})
