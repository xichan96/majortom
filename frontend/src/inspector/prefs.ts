/**
 * Inspector 的停靠 / 尺寸 / 打开状态持久化 + clamp 纯函数（§2.3 / §5.4）。
 *
 * 持久化 key 固定为：
 * - `majortom_inspector_open`
 * - `majortom_inspector_dock` = `right | bottom`
 * - `majortom_inspector_right_width`
 * - `majortom_inspector_bottom_height`
 *
 * 所有尺寸在恢复 / 容器尺寸变化时都按 `.agent-content` 的实际尺寸重新 clamp，
 * 保证对话区域不被挤没。
 */
import type { Dock } from './types'

export const PREFS_KEYS = {
  open: 'majortom_inspector_open',
  dock: 'majortom_inspector_dock',
  rightWidth: 'majortom_inspector_right_width',
  bottomHeight: 'majortom_inspector_bottom_height',
} as const

/** 右侧停靠：默认宽度 / 最小宽度 / 对话区最小宽度（把柄 6px 另计）。 */
export const RIGHT_WIDTH_DEFAULT = 620
export const RIGHT_WIDTH_MIN = 360
export const CHAT_MIN_WIDTH = 280
/** 底部停靠：默认高度 / 最小高度 / 对话区最小高度。 */
export const BOTTOM_HEIGHT_DEFAULT = 380
export const BOTTOM_HEIGHT_MIN = 200
export const CHAT_MIN_HEIGHT = 160
/** 把柄厚度（px），clamp 时预留。 */
export const RESIZER_SIZE = 6
/** 键盘方向键步长（px）。 */
export const RESIZER_STEP = 16

export interface InspectorPrefs {
  open: boolean
  dock: Dock
  /** 显式尺寸；null 表示用默认尺寸（双击复位会清除）。 */
  rightWidth: number | null
  bottomHeight: number | null
}

export const DEFAULT_PREFS: InspectorPrefs = {
  open: false,
  dock: 'right',
  rightWidth: null,
  bottomHeight: null,
}

/** 右侧停靠宽度的上下界：容器宽度决定，保证对话区不被挤没。 */
export function rightWidthBounds(contentWidth: number): { min: number; max: number } {
  const width = Number.isFinite(contentWidth) && contentWidth > 0 ? contentWidth : RIGHT_WIDTH_DEFAULT
  const max = Math.max(RIGHT_WIDTH_MIN, width - CHAT_MIN_WIDTH - RESIZER_SIZE)
  return { min: Math.min(RIGHT_WIDTH_MIN, max), max }
}

/** 底部停靠高度的上下界。 */
export function bottomHeightBounds(contentHeight: number): { min: number; max: number } {
  const height =
    Number.isFinite(contentHeight) && contentHeight > 0 ? contentHeight : BOTTOM_HEIGHT_DEFAULT
  const max = Math.max(BOTTOM_HEIGHT_MIN, height - CHAT_MIN_HEIGHT - RESIZER_SIZE)
  return { min: Math.min(BOTTOM_HEIGHT_MIN, max), max }
}

export function clampNumber(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min
  return Math.min(max, Math.max(min, value))
}

/** 把右侧宽度 clamp 到容器允许的范围。 */
export function clampInspectorSize(
  value: number | null | undefined,
  contentWidth: number,
  axis: 'right' | 'bottom' = 'right',
  contentHeight = 0,
): number {
  if (axis === 'bottom') {
    const { min, max } = bottomHeightBounds(contentHeight)
    return Math.round(clampNumber(value ?? BOTTOM_HEIGHT_DEFAULT, min, max))
  }
  const { min, max } = rightWidthBounds(contentWidth)
  return Math.round(clampNumber(value ?? RIGHT_WIDTH_DEFAULT, min, max))
}

/** 解析持久化字符串；任何非法值都回退到默认值（不抛错）。 */
export function parsePrefs(raw: {
  open?: string | null
  dock?: string | null
  rightWidth?: string | null
  bottomHeight?: string | null
}): InspectorPrefs {
  const open = raw.open === '1' || raw.open === 'true'
  const dock: Dock = raw.dock === 'bottom' ? 'bottom' : 'right'
  const rightWidth = parseSize(raw.rightWidth)
  const bottomHeight = parseSize(raw.bottomHeight)
  return { open, dock, rightWidth, bottomHeight }
}

function parseSize(value: string | null | undefined): number | null {
  if (value === null || value === undefined) return null
  const trimmed = value.trim()
  if (trimmed === '') return null
  const n = Number(trimmed)
  if (!Number.isFinite(n) || n <= 0) return null
  return Math.round(n)
}

/** 序列化持久化字段（写 localStorage 用）。 */
export function serializePrefs(prefs: InspectorPrefs): Record<string, string> {
  const out: Record<string, string> = {
    [PREFS_KEYS.open]: prefs.open ? '1' : '0',
    [PREFS_KEYS.dock]: prefs.dock === 'bottom' ? 'bottom' : 'right',
  }
  if (prefs.rightWidth !== null && Number.isFinite(prefs.rightWidth)) {
    out[PREFS_KEYS.rightWidth] = String(Math.round(prefs.rightWidth))
  } else {
    out[PREFS_KEYS.rightWidth] = ''
  }
  if (prefs.bottomHeight !== null && Number.isFinite(prefs.bottomHeight)) {
    out[PREFS_KEYS.bottomHeight] = String(Math.round(prefs.bottomHeight))
  } else {
    out[PREFS_KEYS.bottomHeight] = ''
  }
  return out
}

/** 从 localStorage 读取（不可用/为空时回退默认值）。 */
export function loadPrefs(storage?: Pick<Storage, 'getItem'> | null): InspectorPrefs {
  const store = storage ?? safeStorage()
  if (!store) return { ...DEFAULT_PREFS }
  try {
    return parsePrefs({
      open: store.getItem(PREFS_KEYS.open),
      dock: store.getItem(PREFS_KEYS.dock),
      rightWidth: store.getItem(PREFS_KEYS.rightWidth),
      bottomHeight: store.getItem(PREFS_KEYS.bottomHeight),
    })
  } catch {
    return { ...DEFAULT_PREFS }
  }
}

/** 写入 localStorage（不可用时静默忽略）。 */
export function savePrefs(prefs: InspectorPrefs, storage?: Pick<Storage, 'setItem'> | null): void {
  const store = storage ?? safeStorage()
  if (!store) return
  try {
    for (const [key, value] of Object.entries(serializePrefs(prefs))) store.setItem(key, value)
  } catch {
    /* 隐私模式 / 配额满：忽略 */
  }
}

/** 双击复位：清除该方向的显式尺寸。 */
export function resetSize(prefs: InspectorPrefs, dock: Dock): InspectorPrefs {
  return dock === 'bottom' ? { ...prefs, bottomHeight: null } : { ...prefs, rightWidth: null }
}

/** 按方向设置显式尺寸（已 clamp 的值）。 */
export function withSize(prefs: InspectorPrefs, dock: Dock, size: number): InspectorPrefs {
  return dock === 'bottom' ? { ...prefs, bottomHeight: size } : { ...prefs, rightWidth: size }
}

/** 当前方向的显式尺寸（未设置时返回 null，交给 CSS 默认值）。 */
export function sizeOf(prefs: InspectorPrefs, dock: Dock): number | null {
  return dock === 'bottom' ? prefs.bottomHeight : prefs.rightWidth
}

function safeStorage(): Storage | null {
  try {
    if (typeof localStorage === 'undefined') return null
    return localStorage
  } catch {
    return null
  }
}
