/**
 * Inspector 的停靠 / 尺寸 / 打开状态持久化 + clamp 纯函数（§2.3 / §5.4）。
 *
 * Inspector 只支持右侧停靠（与工作区文件面板一致），因此不再持久化 dock / 高度；
 * 旧的 `majortom_inspector_dock` / `majortom_inspector_bottom_height` 键被忽略。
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

export function clampNumber(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min
  return Math.min(max, Math.max(min, value))
}

/** 把右侧宽度 clamp 到容器允许的范围。 */
export function clampInspectorSize(value: number | null | undefined, contentWidth: number): number {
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
  const rightWidth = parseSize(raw.rightWidth)
  return { open, dock: 'right', rightWidth, bottomHeight: null }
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
    [PREFS_KEYS.dock]: 'right',
  }
  if (prefs.rightWidth !== null && Number.isFinite(prefs.rightWidth)) {
    out[PREFS_KEYS.rightWidth] = String(Math.round(prefs.rightWidth))
  } else {
    out[PREFS_KEYS.rightWidth] = ''
  }
  out[PREFS_KEYS.bottomHeight] = ''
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

/** 双击复位：清除显式宽度。 */
export function resetSize(prefs: InspectorPrefs): InspectorPrefs {
  return { ...prefs, rightWidth: null }
}

/** 设置显式宽度（已 clamp 的值）。 */
export function withSize(prefs: InspectorPrefs, size: number): InspectorPrefs {
  return { ...prefs, rightWidth: size }
}

/** 当前显式宽度（未设置时返回 null，交给 CSS 默认值）。 */
export function sizeOf(prefs: InspectorPrefs): number | null {
  return prefs.rightWidth
}

function safeStorage(): Storage | null {
  try {
    if (typeof localStorage === 'undefined') return null
    return localStorage
  } catch {
    return null
  }
}
