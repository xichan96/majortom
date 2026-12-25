/**
 * Inspector 的时长 / 偏移 / 百分比格式化（纯函数）。
 *
 * 与消息流共用的 `formatBytes` 来自 `toolFormat.ts`，这里只补 Inspector 需要的
 * 毫秒级精度文案。
 */

/** 毫秒 → `1.2s` / `42ms` / `1m 32s`。 */
export function formatMs(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '—'
  if (ms < 1000) return `${Math.round(ms)}ms`
  if (ms < 10_000) return `${(ms / 1000).toFixed(2)}s`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
  const totalSec = Math.round(ms / 1000)
  const m = Math.floor(totalSec / 60)
  const s = totalSec % 60
  return s === 0 ? `${m}m` : `${m}m ${s}s`
}

/** 毫秒 → 紧凑文案（列表列宽有限）：`8.4s` / `32s` / `1m 32s`。 */
export function formatRowMs(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '—'
  if (ms < 1000) return `${Math.round(ms)}ms`
  if (ms < 10_000) return `${(ms / 1000).toFixed(1)}s`
  const sec = Math.round(ms / 1000)
  if (sec < 60) return `${sec}s`
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return s === 0 ? `${m}m` : `${m}m ${s}s`
}

/** 微秒 → 毫秒。 */
export function usToMs(us: number | undefined): number {
  if (!Number.isFinite(us ?? NaN)) return 0
  return (us as number) / 1000
}

/** 开始偏移文案：`+3.90 s`。 */
export function formatOffsetMs(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '+0.00 s'
  return `+${(ms / 1000).toFixed(2)} s`
}

/** 瀑布条偏移百分比（钳制到 [0, 100]）。 */
export function timelineLeftPct(startMs: number, totalMs: number): number {
  if (!Number.isFinite(totalMs) || totalMs <= 0) return 0
  const pct = (startMs / totalMs) * 100
  return clampPct(pct)
}

/** 瀑布条宽度百分比：按 duration 定宽，最小可见宽度 1.4%，钳制到 [0, 100]。 */
export function timelineWidthPct(durationMs: number, totalMs: number, minPct = 1.4): number {
  if (!Number.isFinite(totalMs) || totalMs <= 0) return minPct
  if (!Number.isFinite(durationMs) || durationMs <= 0) return minPct
  return clampPct(Math.max(minPct, (durationMs / totalMs) * 100))
}

function clampPct(pct: number): number {
  if (!Number.isFinite(pct)) return 0
  return Math.min(100, Math.max(0, pct))
}

/** 百分比文案（统计条/详情用）。 */
export function formatPct(ratio: number): string {
  if (!Number.isFinite(ratio)) return '0%'
  return `${Math.round(ratio * 100)}%`
}

/** 相对主导阶段的宽度百分比（阶段条）。 */
export function phaseBarPct(ms: number, maxMs: number): number {
  if (!Number.isFinite(ms) || ms <= 0) return 0
  if (!Number.isFinite(maxMs) || maxMs <= 0) return 0
  return Math.min(100, Math.max(2, (ms / maxMs) * 100))
}

/** 时间刻度文案：0s / 8s / 16s … */
export function formatTickMs(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '0s'
  const sec = ms / 1000
  if (sec < 10) return `${sec.toFixed(sec % 1 === 0 ? 0 : 1)}s`
  return `${Math.round(sec)}s`
}
