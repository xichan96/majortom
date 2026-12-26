/**
 * 布局断点常量与纯函数（§2.4）。
 *
 * JS `ResizeObserver` 读取 `.agent-content` 的实际 `clientWidth` 后计算布局模式，
 * 再通过 class / data 属性应用到 CSS；CSS 不写 `@container` 阈值、也不复制常量。
 * 这里是断点的唯一来源。
 */

export type LayoutMode = 'wide' | 'medium' | 'narrow'

/** wide：`width >= 960`。 */
export const WIDE_MIN_WIDTH = 960
/** medium：`640 <= width < 960`。 */
export const MEDIUM_MIN_WIDTH = 640

export function layoutMode(contentWidth: number): LayoutMode {
  if (!Number.isFinite(contentWidth)) return 'wide'
  if (contentWidth >= WIDE_MIN_WIDTH) return 'wide'
  if (contentWidth >= MEDIUM_MIN_WIDTH) return 'medium'
  return 'narrow'
}

/** 右侧停靠在 medium / narrow 下是浮层（相对 `.agent-content` 定位）。 */
export function overlayMode(mode: LayoutMode): boolean {
  return mode !== 'wide'
}

/** 窄屏统一全高 sheet（覆盖 `.agent-content`），隐藏把柄。 */
export function sheetMode(mode: LayoutMode): boolean {
  return mode === 'narrow'
}

/** 把柄是否可用：浮层 / sheet 模式隐藏把柄并禁止拖拽。 */
export function resizerEnabled(mode: LayoutMode): boolean {
  return mode === 'wide'
}

/** 把柄方向：右侧停靠竖向拖拽。 */
export function resizerOrientation(): 'vertical' {
  return 'vertical'
}

/** 把柄的 aria-label。 */
export function resizerLabel(): string {
  return '拖拽调整 Trace 宽度'
}

/** 布局 class 名（与 inspector.css 共享）。 */
export function layoutClasses(mode: LayoutMode, open: boolean): string {
  const parts = [`layout-${mode}`, 'dock-right']
  if (overlayMode(mode)) parts.push('is-overlay')
  if (sheetMode(mode)) parts.push('is-sheet')
  if (!open) parts.push('inspector-closed')
  return parts.join(' ')
}
