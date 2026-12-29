/**
 * Inspector 调用列表 + 行内瀑布（§2.2 / §5.6）。
 *
 * - 列：状态图标、名称、目标、耗时、大小、行内瀑布条。
 * - 瀑布条按 start offset 定位、按 duration 定宽；颜色按 kind 区分（LLM 蓝、工具绿、
 *   审批琥珀、MCP 紫、失败珊瑚红）。
 * - 行是可聚焦按钮（Enter/Space 选中），`aria-selected`；选中行保持焦点。
 * - 列表更新保持用户滚动位置；无选中且列表非空时默认选中第一行（由父组件处理）。
 */
import { memo, useEffect, useRef, useState } from 'react'
import { Check, CircleAlert, CircleSlash, LoaderCircle } from 'lucide-react'
import { t } from '../i18n'
import { FileIcon, FolderIcon } from '../components/FileIcon'
import { formatRowMs, formatTickMs, timelineLeftPct, timelineWidthPct } from './format'
import type { InspectorRow, RowStatus } from './types'

export interface InspectorListProps {
  rows: InspectorRow[]
  selectedId: string | null
  onSelect: (id: string) => void
  timelineTotalMs: number
  /** 空态文案（无数据 / 搜索无结果 / 未开启采集…）。 */
  emptyText: string
  /** 列表顶部提示（截断 / legacy / 采集关闭）。 */
  notices?: string[]
  /** 多回合时在行内显示回合标签。 */
  showTurn?: boolean
}

/** 超过该行数启用窗口化渲染，避免大回合一次挂载几百个 DOM 节点。 */
export const VIRTUAL_THRESHOLD = 80
/** 与 .insp-row 的固定高度保持一致。 */
export const LIST_ROW_HEIGHT = 33
/** 视口上下额外渲染的行数。 */
export const LIST_OVERSCAN = 8

/** 计算窗口化渲染的 [start, end) 区间（纯函数，便于测试）。 */
export function virtualRange(
  total: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight = LIST_ROW_HEIGHT,
  overscan = LIST_OVERSCAN,
): { start: number; end: number } {
  if (total <= VIRTUAL_THRESHOLD) return { start: 0, end: total }
  const height = Number.isFinite(viewportHeight) && viewportHeight > 0 ? viewportHeight : 400
  const top = Number.isFinite(scrollTop) && scrollTop > 0 ? scrollTop : 0
  const start = Math.max(0, Math.floor(top / rowHeight) - overscan)
  const end = Math.min(total, Math.ceil((top + height) / rowHeight) + overscan)
  return { start: Math.min(start, end), end }
}

const KIND_LABELS: Record<InspectorRow['kind'], string> = {
  llm: 'LLM',
  tool: '工具',
  approval: '审批',
  mcp: 'MCP',
}

function StatusIcon({ status }: { status: RowStatus }) {
  if (status === 'running') return <LoaderCircle className="insp-spin" aria-hidden="true" />
  if (status === 'error') return <CircleAlert aria-hidden="true" />
  if (status === 'cancelled') return <CircleSlash aria-hidden="true" />
  return <Check aria-hidden="true" />
}

function statusClass(status: RowStatus): string {
  if (status === 'running') return 'running'
  if (status === 'error') return 'failed'
  if (status === 'cancelled') return 'cancelled'
  return 'ok'
}

function statusTitle(status: RowStatus): string {
  if (status === 'running') return t('进行中')
  if (status === 'error') return t('失败')
  if (status === 'cancelled') return t('已中断')
  return t('成功')
}

function TargetCell({ row }: { row: InspectorRow }) {
  if (!row.target) return <span className="insp-target" />
  const mono = row.kind === 'llm' || row.kind === 'mcp'
  return (
    <span className="insp-target">
      {row.targetKind === 'file' && <FileIcon path={row.target} />}
      {row.targetKind === 'dir' && <FolderIcon open />}
      <span className={`insp-target-text${mono ? ' is-mono' : ''}`} title={row.target}>
        {row.target}
      </span>
    </span>
  )
}

interface RowProps {
  row: InspectorRow
  selected: boolean
  onSelect: (id: string) => void
  timelineTotalMs: number
  showTurn: boolean
}

const InspectorListRow = memo(function InspectorListRow({
  row,
  selected,
  onSelect,
  timelineTotalMs,
  showTurn,
}: RowProps) {
  const failed = row.status === 'error'
  const slow = row.kind !== 'llm' && row.durationMs >= 1000
  const left = timelineLeftPct(row.startMs, timelineTotalMs)
  const width = timelineWidthPct(row.durationMs, timelineTotalMs)
  return (
    <button
      type="button"
      role="option"
      aria-selected={selected}
      className={`insp-row${selected ? ' selected' : ''}${failed ? ' is-failed' : ''}${row.status === 'running' ? ' is-running' : ''}`}
      data-row-id={row.id}
      data-turn={row.turnId}
      data-turn-index={row.turnIndex}
      title={`${row.turnLabel} · ${row.name}${row.target ? ` · ${row.target}` : ''}`}
      onClick={() => onSelect(row.id)}
    >
      <span className={`insp-st ${statusClass(row.status)}`} title={statusTitle(row.status)}>
        <StatusIcon status={row.status} />
      </span>
      <span className="insp-name">
        <span className={`insp-kind-dot k-${row.kind}`} title={t(KIND_LABELS[row.kind])} />
        {showTurn && (
          <span className={`insp-turn-tag t-${row.turnIndex}`} title={row.turnId}>
            {row.turnLabel}
          </span>
        )}
        <span className="insp-name-text">{row.name}</span>
        {row.background && (
          <span className="insp-bg-badge" title={t('后台任务')}>
            {t('后台')}
          </span>
        )}
      </span>
      <TargetCell row={row} />
      <span className={`insp-dur${slow ? ' is-slow' : ''}`}>{formatRowMs(row.durationMs)}</span>
      <span className="insp-size">{row.sizeLabel || '—'}</span>
      <span className="insp-wf">
        <span
          className={`insp-wf-bar k-${row.kind}${failed ? ' is-failed' : ''}`}
          style={{ left: `${left}%`, width: `${width}%` }}
          title={`+${(row.startMs / 1000).toFixed(2)}s · ${formatRowMs(row.durationMs)}`}
        />
      </span>
    </button>
  )
})

/** 时间轴刻度（0s / 8s / 16s …）。 */
function TimeTicks({ totalMs }: { totalMs: number }) {
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => formatTickMs(totalMs * f))
  return (
    <span className="insp-time-head">
      {ticks.map((t, i) => (
        <span key={i}>{t}</span>
      ))}
    </span>
  )
}

export function InspectorList({
  rows,
  selectedId,
  onSelect,
  timelineTotalMs,
  emptyText,
  notices = [],
  showTurn = false,
}: InspectorListProps) {
  const listRef = useRef<HTMLDivElement>(null)
  const scrollRef = useRef(0)
  const [viewport, setViewport] = useState({ scrollTop: 0, height: 400 })

  // 列表更新保持用户滚动位置
  useEffect(() => {
    const el = listRef.current
    if (!el) return
    el.scrollTop = scrollRef.current
  }, [rows])

  // 窗口化渲染需要知道列表可视高度；容器变化（停靠切换 / 拖拽）时更新
  useEffect(() => {
    const el = listRef.current
    if (!el) return
    const measure = () => {
      const height = el.clientHeight || 400
      setViewport((prev) => (prev.height === height ? prev : { ...prev, height }))
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  const handleScroll = () => {
    const el = listRef.current
    if (!el) return
    scrollRef.current = el.scrollTop
    if (rows.length > VIRTUAL_THRESHOLD) {
      setViewport((prev) =>
        prev.scrollTop === el.scrollTop ? prev : { ...prev, scrollTop: el.scrollTop },
      )
    }
  }

  const virtual = rows.length > VIRTUAL_THRESHOLD
  const range = virtualRange(rows.length, viewport.scrollTop, viewport.height)
  const visibleRows = virtual ? rows.slice(range.start, range.end) : rows

  return (
    <div className="insp-list-wrap">
      {notices.map((n) => (
        <div className="insp-notice" key={n} role="status">
          {n}
        </div>
      ))}
      <div className="insp-list-head" aria-hidden="true">
        <span />
        <span>{t('名称')}</span>
        <span>{t('目标')}</span>
        <span>{t('耗时')}</span>
        <span>{t('大小')}</span>
        <TimeTicks totalMs={timelineTotalMs} />
      </div>
      <div
        className="insp-list"
        role="listbox"
        aria-label={t('调用列表')}
        ref={listRef}
        onScroll={handleScroll}
      >
        {rows.length === 0 && <div className="insp-list-empty">{emptyText}</div>}
        {virtual && range.start > 0 && (
          <div aria-hidden="true" style={{ height: range.start * LIST_ROW_HEIGHT }} />
        )}
        {visibleRows.map((row) => (
          <InspectorListRow
            key={row.id}
            row={row}
            selected={row.id === selectedId}
            onSelect={onSelect}
            timelineTotalMs={timelineTotalMs}
            showTurn={showTurn}
          />
        ))}
        {virtual && range.end < rows.length && (
          <div aria-hidden="true" style={{ height: (rows.length - range.end) * LIST_ROW_HEIGHT }} />
        )}
      </div>
    </div>
  )
}
