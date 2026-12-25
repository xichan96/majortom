/**
 * Inspector 调用列表 + 行内瀑布（§2.2 / §5.6）。
 *
 * - 列：状态图标、名称、目标、耗时、大小、行内瀑布条。
 * - 瀑布条按 start offset 定位、按 duration 定宽；颜色按 kind 区分（LLM 蓝、工具绿、
 *   审批琥珀、MCP 紫、失败珊瑚红）。
 * - 行是可聚焦按钮（Enter/Space 选中），`aria-selected`；选中行保持焦点。
 * - 列表更新保持用户滚动位置；无选中且列表非空时默认选中第一行（由父组件处理）。
 */
import { memo, useEffect, useRef } from 'react'
import { Check, CircleAlert, CircleSlash, LoaderCircle } from 'lucide-react'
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
  if (status === 'running') return '进行中'
  if (status === 'error') return '失败'
  if (status === 'cancelled') return '已中断 / 未完成'
  return '成功'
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
}

const InspectorListRow = memo(function InspectorListRow({
  row,
  selected,
  onSelect,
  timelineTotalMs,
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
      title={`${row.name}${row.target ? ` · ${row.target}` : ''}`}
      onClick={() => onSelect(row.id)}
    >
      <span className={`insp-st ${statusClass(row.status)}`} title={statusTitle(row.status)}>
        <StatusIcon status={row.status} />
      </span>
      <span className="insp-name">
        <span className={`insp-kind-dot k-${row.kind}`} title={KIND_LABELS[row.kind]} />
        <span className="insp-name-text">{row.name}</span>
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
}: InspectorListProps) {
  const listRef = useRef<HTMLDivElement>(null)
  const scrollRef = useRef(0)

  // 列表更新保持用户滚动位置
  useEffect(() => {
    const el = listRef.current
    if (!el) return
    el.scrollTop = scrollRef.current
  }, [rows])

  const handleScroll = () => {
    const el = listRef.current
    if (el) scrollRef.current = el.scrollTop
  }

  return (
    <div className="insp-list-wrap">
      {notices.map((n) => (
        <div className="insp-notice" key={n} role="status">
          {n}
        </div>
      ))}
      <div className="insp-list-head" aria-hidden="true">
        <span />
        <span>名称</span>
        <span>目标</span>
        <span>耗时</span>
        <span>大小</span>
        <TimeTicks totalMs={timelineTotalMs} />
      </div>
      <div
        className="insp-list"
        role="listbox"
        aria-label="调用列表"
        ref={listRef}
        onScroll={handleScroll}
      >
        {rows.length === 0 && <div className="insp-list-empty">{emptyText}</div>}
        {rows.map((row) => (
          <InspectorListRow
            key={row.id}
            row={row}
            selected={row.id === selectedId}
            onSelect={onSelect}
            timelineTotalMs={timelineTotalMs}
          />
        ))}
      </div>
    </div>
  )
}
