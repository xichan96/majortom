/**
 * Inspector 详情区（概览 / 参数 / 结果）高度的持久化 + clamp 纯函数。
 *
 * 列表与详情在 `.insp-content` 内上下排列，中间的分隔把柄调整详情区高度
 * （`--insp-detail-h`），与右侧面板宽度（`--inspector-size`）互不影响。
 * 上下界由 `.insp-content` 的实际高度决定，保证列表至少留出 `DETAIL_LIST_MIN`。
 */
export const DETAIL_HEIGHT_KEY = 'majortom_inspector_detail_height'

/** 详情区默认高度（px，与 inspector.css 的 280px 对齐）。 */
export const DETAIL_HEIGHT_DEFAULT = 280
/** 详情区最小高度（px，保证标题栏 + 一行内容可见）。 */
export const DETAIL_HEIGHT_MIN = 120
/** 列表区最小高度（px）。 */
export const DETAIL_LIST_MIN = 120
/** 分隔把柄厚度（px），clamp 时预留。 */
export const DETAIL_RESIZER_SIZE = 6

/** 详情区高度的上下界：容器高度决定，保证列表不被挤没。 */
export function detailHeightBounds(contentHeight: number): { min: number; max: number } {
  const height =
    Number.isFinite(contentHeight) && contentHeight > 0 ? contentHeight : DETAIL_HEIGHT_DEFAULT * 2
  const max = Math.max(
    DETAIL_HEIGHT_MIN,
    height - DETAIL_LIST_MIN - DETAIL_RESIZER_SIZE,
  )
  return { min: Math.min(DETAIL_HEIGHT_MIN, max), max }
}

/** 把详情区高度 clamp 到容器允许的范围。 */
export function clampDetailHeight(
  value: number | null | undefined,
  contentHeight: number,
): number {
  const { min, max } = detailHeightBounds(contentHeight)
  const raw = value ?? DETAIL_HEIGHT_DEFAULT
  if (!Number.isFinite(raw)) return Math.round(min)
  return Math.round(Math.min(max, Math.max(min, raw)))
}

/** 解析持久化字符串；任何非法值都回退到默认值（不抛错）。 */
export function parseDetailHeight(value: string | null | undefined): number | null {
  if (value === null || value === undefined) return null
  const trimmed = value.trim()
  if (trimmed === '') return null
  const n = Number(trimmed)
  if (!Number.isFinite(n) || n <= 0) return null
  return Math.round(n)
}

/** 从 localStorage 读取显式高度（null = 用 CSS 默认值）。 */
export function loadDetailHeight(storage?: Pick<Storage, 'getItem'> | null): number | null {
  const store = storage ?? safeStorage()
  if (!store) return null
  try {
    return parseDetailHeight(store.getItem(DETAIL_HEIGHT_KEY))
  } catch {
    return null
  }
}

/** 写入 localStorage；传 null 表示清除显式高度（双击复位）。 */
export function saveDetailHeight(
  height: number | null,
  storage?: Pick<Storage, 'setItem' | 'removeItem'> | null,
): void {
  const store = storage ?? safeStorage()
  if (!store) return
  try {
    if (height === null || !Number.isFinite(height)) {
      store.removeItem(DETAIL_HEIGHT_KEY)
      return
    }
    store.setItem(DETAIL_HEIGHT_KEY, String(Math.round(height)))
  } catch {
    /* 隐私模式 / 配额满：忽略 */
  }
}

function safeStorage(): Storage | null {
  try {
    if (typeof localStorage === 'undefined') return null
    return localStorage
  } catch {
    return null
  }
}
