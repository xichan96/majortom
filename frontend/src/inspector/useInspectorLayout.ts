/**
 * Inspector 布局状态（§2.4 / §5.4）。
 *
 * - `.agent-content` 的 `clientWidth` 由 `ResizeObserver` 读取（唯一判定来源），
 *   计算 `layoutMode` / `overlayMode` / `bottomDetailMode` 并应用 class。
 * - 停靠位置、尺寸、打开状态持久化到 localStorage；恢复时按容器实际尺寸重新 clamp。
 * - 容器宽度变化（侧边栏折叠等）时重新 clamp 已保存尺寸并切换布局模式。
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { layoutClasses, layoutMode as computeLayoutMode, type LayoutMode } from './breakpoints'
import {
  clampInspectorSize,
  loadPrefs,
  resetSize,
  savePrefs,
  sizeOf,
  withSize,
  type InspectorPrefs,
} from './prefs'
import type { Dock } from './types'

export interface InspectorLayout {
  prefs: InspectorPrefs
  layoutMode: LayoutMode
  classes: string
  /** 当前方向的尺寸（px，已 clamp）。 */
  size: number
  contentWidth: number
  contentHeight: number
  /** 容器元素 ref（同时用于写 `--inspector-size`）。 */
  contentRef: React.RefObject<HTMLDivElement>
  setOpen: (open: boolean) => void
  toggleOpen: () => void
  setDock: (dock: Dock) => void
  /** 拖拽 / 键盘 / 双击产生的尺寸（已 clamp，commit=true 时持久化）。 */
  setSize: (size: number, commit: boolean) => void
  /** 双击复位该方向默认尺寸并清除持久化。 */
  resetSize: () => void
  /** 容器尺寸变化后重新 clamp（ResizeObserver 回调内部调用）。 */
  syncContainer: (width: number, height: number) => void
}

export function useInspectorLayout(): InspectorLayout {
  const [prefs, setPrefs] = useState<InspectorPrefs>(() => loadPrefs())
  const [contentWidth, setContentWidth] = useState(0)
  const [contentHeight, setContentHeight] = useState(0)
  const contentRef = useRef<HTMLDivElement>(null)
  const prefsRef = useRef(prefs)
  prefsRef.current = prefs

  const layoutMode = useMemo(() => computeLayoutMode(contentWidth), [contentWidth])

  const persist = useCallback((next: InspectorPrefs) => {
    savePrefs(next)
  }, [])

  const update = useCallback(
    (fn: (prev: InspectorPrefs) => InspectorPrefs, commit: boolean) => {
      setPrefs((prev) => {
        const next = fn(prev)
        if (commit) persist(next)
        return next
      })
    },
    [persist],
  )

  const setOpen = useCallback(
    (open: boolean) => update((prev) => ({ ...prev, open }), true),
    [update],
  )
  const toggleOpen = useCallback(
    () => update((prev) => ({ ...prev, open: !prev.open }), true),
    [update],
  )
  const setDock = useCallback(
    (dock: Dock) => update((prev) => ({ ...prev, dock }), true),
    [update],
  )
  const setSize = useCallback(
    (size: number, commit: boolean) => {
      const dock = prefsRef.current.dock
      const clamped = clampInspectorSize(size, contentWidth, dock === 'bottom' ? 'bottom' : 'right', contentHeight)
      update((prev) => withSize(prev, prev.dock, clamped), commit)
    },
    [contentWidth, contentHeight, update],
  )
  const resetSizeCb = useCallback(
    () => update((prev) => resetSize(prev, prev.dock), true),
    [update],
  )

  /** ResizeObserver 回调里先按新宽度 clamp 已保存尺寸，再应用布局。 */
  const syncContainer = useCallback((width: number, height: number) => {
    setContentWidth(width)
    setContentHeight(height)
    const current = prefsRef.current
    const axis = current.dock === 'bottom' ? 'bottom' : 'right'
    const saved = sizeOf(current, current.dock)
    if (saved !== null) {
      const clamped = clampInspectorSize(saved, width, axis, height)
      if (clamped !== saved) {
        setPrefs((prev) => {
          const next = withSize(prev, prev.dock, clamped)
          savePrefs(next)
          return next
        })
      }
    }
  }, [])

  // ResizeObserver 监听 .agent-content（唯一断点来源，不依赖 window.resize）
  useEffect(() => {
    const el = contentRef.current
    if (!el) return
    const apply = () => {
      const rect = el.getBoundingClientRect()
      const width = el.clientWidth || rect.width
      const height = el.clientHeight || rect.height
      syncContainer(width, height)
    }
    apply()
    if (typeof ResizeObserver === 'undefined') {
      window.addEventListener('resize', apply)
      return () => window.removeEventListener('resize', apply)
    }
    const ro = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1]
      const box = entry?.contentRect
      const width = el.clientWidth || box?.width || 0
      const height = el.clientHeight || box?.height || 0
      syncContainer(width, height)
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [syncContainer])

  // 把当前尺寸写到 CSS 变量（拖拽期间由 Resizer 直接写，避免 React 重算）
  const size = useMemo(() => {
    const axis = prefs.dock === 'bottom' ? 'bottom' : 'right'
    return clampInspectorSize(sizeOf(prefs, prefs.dock), contentWidth, axis, contentHeight)
  }, [prefs, contentWidth, contentHeight])

  useEffect(() => {
    const el = contentRef.current
    if (!el) return
    if (sizeOf(prefs, prefs.dock) === null) {
      el.style.removeProperty('--inspector-size')
      return
    }
    el.style.setProperty('--inspector-size', `${size}px`)
  }, [prefs, size])

  const classes = useMemo(
    () => layoutClasses(layoutMode, prefs.dock, prefs.open),
    [layoutMode, prefs.dock, prefs.open],
  )

  return {
    prefs,
    layoutMode,
    classes,
    size,
    contentWidth,
    contentHeight,
    contentRef,
    setOpen,
    toggleOpen,
    setDock,
    setSize,
    resetSize: resetSizeCb,
    syncContainer,
  }
}
