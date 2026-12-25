/**
 * Inspector 抽屉外壳（§2.2 / §5.4）。
 *
 * 标题栏（标题、当前回合 chip、实时状态 chip、停靠切换、关闭）、统计条（6 项）、
 * 工具栏（筛选 + 搜索）、调用列表 / 详情。
 *
 * 布局由 `.agent-content` 上的 class 驱动（`layout-*` / `dock-*` / `is-overlay` /
 * `is-sheet` / `detail-sheet`）；这里只负责内容与状态。
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  Activity,
  CircleAlert,
  Download,
  FileJson,
  FileText,
  PanelBottom,
  PanelRight,
  Search,
  X,
} from 'lucide-react'
import { t } from '../i18n'
import { InspectorDetail, type DetailTab } from './InspectorDetail'
import { InspectorList } from './InspectorList'
import { FILTER_LABELS, filterCounts, filterInspectorRows } from './model'
import { formatMs } from './format'
import { bottomDetailMode, sheetMode, type LayoutMode } from './breakpoints'
import {
  buildInspectorExport,
  downloadTextFile,
  exportFilename,
  inspectorExportJSON,
  inspectorExportMarkdown,
} from './export'
import type { Dock, InspectorModel, InspectorState, TurnMeta } from './types'
import type { InspectorFilter } from './model'

export interface InspectorPanelProps {
  sessionId: string
  model: InspectorModel
  state: InspectorState
  dock: Dock
  layout: LayoutMode
  onDockChange: (dock: Dock) => void
  onClose: () => void
  onRetry: () => void
  /** 可切换的回合列表（最新在前）；为空时退化为只显示当前回合 chip。 */
  turns?: TurnMeta[]
  selectedTurnId?: string
  onSelectTurn?: (turnId: string) => void
}

const FILTERS: InspectorFilter[] = ['all', 'tool', 'failed', 'slow']

/** 状态 chip 文案。 */
function statusChip(state: InspectorState, model: InspectorModel): { text: string; cls: string } {
  if (state.error) return { text: t('读取失败'), cls: 'chip chip-coral' }
  if (state.loading) return { text: t('加载中…'), cls: 'chip' }
  if (model.rows.some((r) => r.status === 'running')) return { text: t('实时'), cls: 'chip chip-mint' }
  if (!state.available) return { text: t('无数据'), cls: 'chip' }
  if (!state.captureEnabled) return { text: t('未开启采集'), cls: 'chip chip-amber' }
  return { text: t('历史'), cls: 'chip' }
}

function turnLabel(turn: TurnMeta): string {
  const base =
    turn.turn !== undefined
      ? `Turn ${turn.turn}`
      : turn.turnId
        ? `Turn ${turn.turnId.slice(0, 8)}`
        : 'Turn'
  if (turn.ongoing && !turn.complete) return `${base} · ${t('进行中')}`
  if (turn.status === 'error') return `${base} · ${t('失败')}`
  if (turn.status === 'cancelled') return `${base} · ${t('已中断')}`
  return base
}

/** 空态文案（区分无数据 / 未开启采集 / 搜索无结果）。 */
function emptyStateText(state: InspectorState, model: InspectorModel, filtered: boolean): string {
  if (state.error) return t('读取失败，请重试')
  if (state.loading) return t('加载中…')
  if (filtered) return t('没有匹配的记录')
  if (!state.available) {
    return state.captureEnabled ? t('暂无调用记录') : t('当前未开启采集，暂无调用记录')
  }
  if (!model.rows.length) return t('暂无调用记录')
  return t('没有匹配的记录')
}

export function InspectorPanel({
  sessionId,
  model,
  state,
  dock,
  layout,
  onDockChange,
  onClose,
  onRetry,
  turns = [],
  selectedTurnId = '',
  onSelectTurn,
}: InspectorPanelProps) {
  const [filter, setFilter] = useState<InspectorFilter>('all')
  const [query, setQuery] = useState('')
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [tab, setTab] = useState<DetailTab>('overview')
  const [sheetDetailOpen, setSheetDetailOpen] = useState(false)
  const [exportOpen, setExportOpen] = useState(false)
  const exportRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!exportOpen) return
    const onPointerDown = (event: PointerEvent) => {
      if (exportRef.current && !exportRef.current.contains(event.target as Node)) {
        setExportOpen(false)
      }
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setExportOpen(false)
    }
    document.addEventListener('pointerdown', onPointerDown)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [exportOpen])

  const canExport = Boolean(state.turnMeta || model.rows.length > 0 || state.spans.length > 0)
  const runExport = (ext: 'json' | 'md') => {
    const data = buildInspectorExport({ sessionId, state, model })
    const content = ext === 'json' ? inspectorExportJSON(data) : inspectorExportMarkdown(data)
    const filename = exportFilename(sessionId, state.turnMeta?.turn, ext)
    downloadTextFile(
      filename,
      content,
      ext === 'json' ? 'application/json;charset=utf-8' : 'text/markdown;charset=utf-8',
    )
    setExportOpen(false)
  }

  const counts = useMemo(() => filterCounts(model.rows), [model.rows])
  const rows = useMemo(
    () => filterInspectorRows(model.rows, filter, query),
    [model.rows, filter, query],
  )
  // 无选中且列表非空时默认选中第一行
  const effectiveSelectedId = useMemo(() => {
    if (selectedId && rows.some((r) => r.id === selectedId)) return selectedId
    return rows[0]?.id ?? null
  }, [rows, selectedId])

  const selectedRow = useMemo(
    () => rows.find((r) => r.id === effectiveSelectedId) ?? null,
    [rows, effectiveSelectedId],
  )

  const selectRow = (id: string) => {
    setSelectedId(id)
    setTab('overview')
    if (bottomDetailMode(layout) === 'sheet') setSheetDetailOpen(true)
  }

  const turnOptions = turns.length > 0 ? turns : state.turnMeta ? [state.turnMeta] : []
  const activeTurnId = selectedTurnId || state.turnMeta?.turnId || ''

  const notices: string[] = []
  if (model.truncated) {
    notices.push(t('数据不完整（已截断 {n} 条）', { n: state.turnMeta?.droppedSpans ?? '—' }))
  }
  if (model.legacy) notices.push(t('旧格式 trace（已做兼容归一化）'))
  if (state.available && !state.captureEnabled) notices.push(t('当前未开启采集（历史数据）'))
  if (state.scanTruncated) notices.push(t('数据不完整（会话扫描已截断）'))

  const sheet = bottomDetailMode(layout) === 'sheet'
  const showSheetDetail = sheet && sheetDetailOpen && selectedRow !== null
  const compact = sheetMode(layout)
  // 底部停靠（wide / medium）：列表在左，详情作为 .inspector 的直接子项放进右侧 grid 列；
  // 右侧停靠时列表和详情仍在 .insp-content 内上下排列。
  const sideBySide = dock === 'bottom' && !sheet

  const stats = [
    { label: t('总耗时'), value: formatMs(model.stats.totalMs), cls: '' },
    { label: 'LLM', value: formatMs(model.stats.llmMs), cls: '' },
    { label: t('工具 / MCP'), value: formatMs(model.stats.toolMs), cls: '' },
    { label: t('审批等待'), value: formatMs(model.stats.approvalMs), cls: 'is-warn' },
    { label: t('失败'), value: String(model.stats.failed), cls: model.stats.failed > 0 ? 'is-failed' : '' },
    { label: t('峰值并发'), value: String(model.stats.peakConcurrency), cls: '' },
  ]

  const listEl = (
    <InspectorList
      rows={rows}
      selectedId={effectiveSelectedId}
      onSelect={selectRow}
      timelineTotalMs={model.timelineTotalMs}
      emptyText={emptyStateText(state, model, Boolean(query.trim()) || filter !== 'all')}
      notices={notices}
    />
  )
  const detailEl = (
    <InspectorDetail
      row={selectedRow}
      tab={tab}
      onTabChange={setTab}
      legacyHistory={Boolean(model.legacy)}
      trimmed={Boolean(model.truncated)}
    />
  )

  return (
    <aside className="inspector" aria-label={t('工具调用检查器')}>
      <div className="insp-head">
        <div className="insp-head-row">
          <span className="insp-title">
            <Activity aria-hidden="true" />
            Inspector
          </span>
          {turnOptions.length > 1 && onSelectTurn ? (
            <select
              className="insp-turn-select"
              aria-label={t('选择回合')}
              value={activeTurnId}
              onChange={(e) => onSelectTurn(e.target.value)}
            >
              {turnOptions.map((turn) => (
                <option key={turn.turnId} value={turn.turnId}>
                  {turnLabel(turn)}
                </option>
              ))}
            </select>
          ) : (
            state.turnMeta?.turn !== undefined && (
              <span className="chip chip-mint">Turn {state.turnMeta.turn}</span>
            )
          )}
          <span className={statusChip(state, model).cls}>{statusChip(state, model).text}</span>
          <span className="spacer" />
          <div className="insp-export" ref={exportRef}>
            <button
              type="button"
              className="icon-btn sm"
              title={t('导出当前回合')}
              aria-label={t('导出当前回合')}
              aria-haspopup="menu"
              aria-expanded={exportOpen}
              disabled={!canExport}
              onClick={() => setExportOpen((v) => !v)}
            >
              <Download />
            </button>
            {exportOpen && (
              <div className="insp-export-menu" role="menu" aria-label={t('导出格式')}>
                <button type="button" role="menuitem" onClick={() => runExport('json')}>
                  <FileJson aria-hidden="true" />
                  {t('导出 JSON')}
                </button>
                <button type="button" role="menuitem" onClick={() => runExport('md')}>
                  <FileText aria-hidden="true" />
                  {t('导出 Markdown')}
                </button>
              </div>
            )}
          </div>
          {!compact && (
            <div className="insp-dock-seg" role="group" aria-label={t('停靠位置')}>
              <button
                type="button"
                className={dock === 'right' ? 'on' : ''}
                aria-pressed={dock === 'right'}
                title={t('停靠到右侧')}
                aria-label={t('停靠到右侧')}
                onClick={() => onDockChange('right')}
              >
                <PanelRight />
              </button>
              <button
                type="button"
                className={dock === 'bottom' ? 'on' : ''}
                aria-pressed={dock === 'bottom'}
                title={t('停靠到底部')}
                aria-label={t('停靠到底部')}
                onClick={() => onDockChange('bottom')}
              >
                <PanelBottom />
              </button>
            </div>
          )}
          <button
            type="button"
            className="icon-btn sm"
            title={t('关闭 Inspector')}
            aria-label={t('关闭 Inspector')}
            onClick={onClose}
          >
            <X />
          </button>
        </div>
        <div className="insp-sub">
          {t('会话 {id} · 工具调用与 LLM 阶段时序', { id: sessionId || '—' })}
        </div>
      </div>

      <div className="insp-stats">
        {stats.map((s) => (
          <div className="insp-stat" key={s.label}>
            <span className="insp-stat-label">{s.label}</span>
            <b className={s.cls}>{s.value}</b>
          </div>
        ))}
      </div>

      <div className="insp-toolbar">
        <div className="insp-filters" role="group" aria-label={t('筛选')}>
          {FILTERS.map((f) => (
            <button
              key={f}
              type="button"
              className={`insp-fchip${filter === f ? ' on' : ''}`}
              data-filter={f}
              aria-pressed={filter === f}
              onClick={() => setFilter(f)}
            >
              {t(FILTER_LABELS[f])}
              <em>{counts[f]}</em>
            </button>
          ))}
        </div>
        <label className="insp-search">
          <Search aria-hidden="true" />
          <input
            type="search"
            placeholder={t('搜索工具 / 目标 / 参数…')}
            aria-label={t('搜索调用')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </label>
      </div>

      {state.error && (
        <div className="insp-error" role="alert">
          <CircleAlert aria-hidden="true" />
          <span>{state.error}</span>
          <button type="button" className="btn btn-sm btn-ghost" onClick={onRetry}>
            {t('重试')}
          </button>
        </div>
      )}

      <div className="insp-content">
        {showSheetDetail && selectedRow ? (
          <InspectorDetail
            row={selectedRow}
            tab={tab}
            onTabChange={setTab}
            onBack={() => setSheetDetailOpen(false)}
            legacyHistory={Boolean(model.legacy)}
            trimmed={Boolean(model.truncated)}
          />
        ) : sideBySide ? (
          listEl
        ) : (
          <>
            {listEl}
            {!sheet && detailEl}
          </>
        )}
      </div>
      {sideBySide && detailEl}
    </aside>
  )
}
