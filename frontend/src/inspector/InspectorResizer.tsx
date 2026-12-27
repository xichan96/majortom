/**
 * 分隔把柄（§2.3 / §5.4 / §5.6）。
 *
 * - `role="separator"`、`tabindex="0"`、`aria-orientation`、`aria-label`，并**必须**同步
 *   `aria-valuemin` / `aria-valuemax` / `aria-valuenow`（当前宽度或高度 px）。
 * - 拖拽过程中实时调整尺寸（带最小 / 最大约束），直接写 CSS 变量更新尺寸（不触发
 *   列表模型重算），松手后再提交 React 状态并持久化。
 * - 拖拽时全局光标锁定为 `col-resize`，禁止选中文本。
 * - 双击把柄恢复该方向默认尺寸，并持久化清除显式尺寸。
 * - 键盘方向键每次调整 16px，调整后立即更新尺寸、`aria-valuenow` 并持久化。
 * - 浮层 / 窄屏 sheet 模式隐藏把柄并禁止拖拽（由父组件不渲染 / `disabled` 控制）。
 */
import { useCallback, useRef, useState } from 'react'
import { t } from '../i18n'
import { RESIZER_STEP, clampInspectorSize, rightWidthBounds } from './prefs'
import { resizerLabel, resizerOrientation } from './breakpoints'
import type { Dock } from './types'

export interface InspectorResizerProps {
  /** 已废弃：Inspector 只停靠在右侧，保留仅为兼容旧调用。 */
  dock?: Dock
  /** 当前尺寸（px，已 clamp）。 */
  size: number
  /** 容器尺寸（用于 clamp 上下界）。 */
  contentWidth: number
  contentHeight: number
  /** 拖拽 / 键盘 / 双击产生的新尺寸（已 clamp）。 */
  onResize: (size: number, commit: boolean) => void
  /** 双击复位默认尺寸。 */
  onReset: () => void
  /** 父容器（写 CSS 变量用）。 */
  targetRef?: React.RefObject<HTMLElement | null>
  /** 写入的 CSS 变量名，默认 `--inspector-size`（工作区文件面板用 `--files-panel-size`）。 */
  cssVar?: string
  /** 把柄 aria-label（默认「拖拽调整 Inspector 宽度」）。 */
  label?: string
  /**
   * 方向：`vertical`（默认，左右拖拽调整宽度）/ `horizontal`（上下拖拽调整高度）。
   * 高度模式下拖拽方向反转：把柄在下方窗口的上沿，向上拖变高。
   */
  orientation?: 'vertical' | 'horizontal'
  /** 高度模式下的上下界（px）；缺省时用宽度模式的上下界。 */
  bounds?: { min: number; max: number }
  /**
   * 宽度模式下的把柄所在侧：`left`（默认）表示把柄在面板左缘、向左拖变宽
   * （右侧停靠的 Inspector / 文件面板）；`right` 表示把柄在面板右缘、向右拖变宽
   * （工作区文件面板内的文件树，把柄夹在文件列表与详情之间）。
   */
  anchor?: 'left' | 'right'
  disabled?: boolean
}

export function InspectorResizer({
  size,
  contentWidth,
  onResize,
  onReset,
  targetRef,
  cssVar = '--inspector-size',
  label,
  orientation = 'vertical',
  bounds: boundsProp,
  anchor = 'left',
  disabled = false,
}: InspectorResizerProps) {
  const [dragging, setDragging] = useState(false)
  const dragRef = useRef<{ pointerId: number; start: number; base: number } | null>(null)
  const elRef = useRef<HTMLDivElement>(null)

  const horizontal = orientation === 'horizontal'
  const bounds = boundsProp ?? rightWidthBounds(contentWidth)

  const applySize = useCallback(
    (next: number, commit: boolean) => {
      const clamped = boundsProp
        ? Math.round(Math.min(boundsProp.max, Math.max(boundsProp.min, next)))
        : clampInspectorSize(next, contentWidth)
      // 拖拽期间直接写 CSS 变量，避免触发列表模型重算
      const target = targetRef?.current
      if (target) target.style.setProperty(cssVar, `${clamped}px`)
      onResize(clamped, commit)
    },
    [boundsProp, contentWidth, onResize, targetRef, cssVar],
  )

  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (disabled || e.button !== 0) return
    const el = elRef.current
    if (!el) return
    const start = horizontal ? e.clientY : e.clientX
    dragRef.current = { pointerId: e.pointerId, start, base: size }
    try {
      el.setPointerCapture(e.pointerId)
    } catch {
      /* happy-dom / 旧浏览器可能没有 pointer capture */
    }
    setDragging(true)
    if (typeof document !== 'undefined') {
      document.body.classList.add('is-resizing', horizontal ? 'resizing-row' : 'resizing-col')
    }
    e.preventDefault()
  }

  const onPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current
    if (!drag || drag.pointerId !== e.pointerId) return
    const delta = (horizontal ? e.clientY : e.clientX) - drag.start
    // 把柄在面板左缘：向左拖变宽；把柄在面板右缘：向右拖变宽；下方窗口上沿：向上拖变高
    const sign = horizontal ? -1 : anchor === 'right' ? 1 : -1
    applySize(drag.base + sign * delta, false)
  }

  const endDrag = (e?: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current
    if (!drag) return
    if (e && e.pointerId !== drag.pointerId) return
    const el = elRef.current
    try {
      el?.releasePointerCapture(drag.pointerId)
    } catch {
      /* ignore */
    }
    dragRef.current = null
    setDragging(false)
    if (typeof document !== 'undefined') {
      document.body.classList.remove('is-resizing', 'resizing-col', 'resizing-row')
    }
    // 松手后提交 React 状态并持久化
    const target = targetRef?.current
    const raw = target?.style.getPropertyValue(cssVar) || ''
    const parsed = Number.parseFloat(raw)
    applySize(Number.isFinite(parsed) ? parsed : size, true)
  }

  const onKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (disabled) return
    const key = e.key
    let delta = 0
    if (horizontal) {
      if (key === 'ArrowUp') delta = RESIZER_STEP
      else if (key === 'ArrowDown') delta = -RESIZER_STEP
    } else if (anchor === 'right') {
      if (key === 'ArrowRight') delta = RESIZER_STEP
      else if (key === 'ArrowLeft') delta = -RESIZER_STEP
    } else if (key === 'ArrowLeft') delta = RESIZER_STEP
    else if (key === 'ArrowRight') delta = -RESIZER_STEP
    if (delta === 0) return
    e.preventDefault()
    // 键盘调整后立即更新尺寸、aria-valuenow 并持久化
    applySize(size + delta, true)
  }

  const onDoubleClick = () => {
    if (disabled) return
    const target = targetRef?.current
    if (target) target.style.removeProperty(cssVar)
    onReset()
  }

  return (
    <div
      ref={elRef}
      className={`insp-resizer${horizontal ? ' insp-resizer-row' : ''}${dragging ? ' dragging' : ''}`}
      role="separator"
      tabIndex={disabled ? -1 : 0}
      aria-orientation={horizontal ? 'horizontal' : resizerOrientation()}
      aria-label={t(label ?? resizerLabel())}
      aria-valuemin={Math.round(bounds.min)}
      aria-valuemax={Math.round(bounds.max)}
      aria-valuenow={Math.round(size)}
      aria-disabled={disabled || undefined}
      title={t('拖拽调整尺寸，双击恢复默认')}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onKeyDown={onKeyDown}
      onDoubleClick={onDoubleClick}
    />
  )
}
