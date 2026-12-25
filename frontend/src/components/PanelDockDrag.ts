/**
 * 面板拖动换位（Inspector / 工作区文件面板共用）。
 *
 * 拖动面板标题栏（`.insp-head`）即可把整个面板在「右侧停靠」与「底部停靠」之间换位：
 * 指针移动超过阈值后进入拖拽态，按指针相对 `.agent-content` 容器的位置判断落点
 * （左/右半边 → 右侧停靠，下/上半边 → 底部停靠），松手提交 `onDockChange`。
 *
 * - 只接管标题栏，不拦截按钮、下拉与输入框上的按下（保证关闭/刷新/导出可点）。
 * - 窄屏 sheet / 浮层模式下不启用（由调用方控制 `enabled`）。
 * - 拖拽中在容器上显示落点提示（`.is-drop-right` / `.is-drop-bottom`）。
 */
import { useCallback, useRef, useState } from 'react'
import type { Dock } from '../inspector/types'

/** 进入拖拽的最小位移（px）。 */
const DRAG_THRESHOLD = 6

export interface UsePanelDockDragOptions {
  /** 当前停靠位置。 */
  dock: Dock
  /** 是否允许拖动（窄屏 / 浮层关闭）。 */
  enabled: boolean
  /** 松手时提交新的停靠位置。 */
  onDockChange: (dock: Dock) => void
}

export interface PanelDockDrag {
  /** 挂到面板标题栏容器上。 */
  onPointerDown: (e: React.PointerEvent<HTMLElement>) => void
  onPointerMove: (e: React.PointerEvent<HTMLElement>) => void
  onPointerUp: (e: React.PointerEvent<HTMLElement>) => void
  onPointerCancel: (e: React.PointerEvent<HTMLElement>) => void
  /** 正在拖拽（用于面板样式）。 */
  dragging: boolean
  /** 当前落点提示；未拖拽时为 null。 */
  dropDock: Dock | null
}

interface DragState {
  pointerId: number
  startX: number
  startY: number
  active: boolean
  drop: Dock | null
}

/** 交互元素上按下时不启动拖动。 */
const INTERACTIVE = 'button, a, input, select, textarea, [role="menuitem"]'

/** 按指针在容器内的位置判定落点：靠下 → 底部，其余按左右半边 → 右侧。 */
export function dockForPoint(rect: DOMRect, x: number, y: number): Dock {
  const rx = rect.width > 0 ? (x - rect.left) / rect.width : 1
  const ry = rect.height > 0 ? (y - rect.top) / rect.height : 0
  // 下方 45% 视为底部停靠；否则按左右半边划分（左半边同样落到右侧停靠，
  // 因为面板只有右侧 / 底部两种停靠位）。
  void rx
  return ry > 0.55 ? 'bottom' : 'right'
}

export function usePanelDockDrag({ dock, enabled, onDockChange }: UsePanelDockDragOptions): PanelDockDrag {
  const [dragging, setDragging] = useState(false)
  const [dropDock, setDropDock] = useState<Dock | null>(null)
  const dragRef = useRef<DragState | null>(null)
  const dockRef = useRef(dock)
  dockRef.current = dock

  const onPointerDown = useCallback(
    (e: React.PointerEvent<HTMLElement>) => {
      if (!enabled || e.button !== 0) return
      const target = e.target as HTMLElement | null
      if (target?.closest(INTERACTIVE)) return
      dragRef.current = {
        pointerId: e.pointerId,
        startX: e.clientX,
        startY: e.clientY,
        active: false,
        drop: null,
      }
    },
    [enabled],
  )

  const onPointerMove = useCallback(
    (e: React.PointerEvent<HTMLElement>) => {
      const drag = dragRef.current
      if (!drag || drag.pointerId !== e.pointerId) return
      if (!drag.active) {
        const moved = Math.abs(e.clientX - drag.startX) + Math.abs(e.clientY - drag.startY)
        if (moved < DRAG_THRESHOLD) return
        drag.active = true
        setDragging(true)
        if (typeof document !== 'undefined') document.body.classList.add('is-dragging-panel')
      }
      const container = (e.currentTarget as HTMLElement).closest('.agent-content')
      if (!container) return
      const drop = dockForPoint(container.getBoundingClientRect(), e.clientX, e.clientY)
      drag.drop = drop
      setDropDock(drop)
    },
    [],
  )

  const endDrag = useCallback(
    (e?: React.PointerEvent<HTMLElement>) => {
      const drag = dragRef.current
      if (!drag) return
      if (e && e.pointerId !== drag.pointerId) return
      dragRef.current = null
      setDragging(false)
      setDropDock(null)
      if (typeof document !== 'undefined') document.body.classList.remove('is-dragging-panel')
      if (drag.active && drag.drop && drag.drop !== dockRef.current) onDockChange(drag.drop)
    },
    [onDockChange],
  )

  return {
    onPointerDown,
    onPointerMove,
    onPointerUp: endDrag,
    onPointerCancel: endDrag,
    dragging,
    dropDock,
  }
}
