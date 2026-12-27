/**
 * Inspector 抽屉外壳（§2.2 / §5.4）。
 *
 * 标题栏（标题、当前回合 chip、实时状态 chip、关闭）、统计条（6 项）、
 * 工具栏（筛选 + 搜索）、调用列表 / 详情。
 *
 * 布局由 `.agent-content` 上的 class 驱动（`layout-*` / `dock-right` / `is-overlay` /
 * `is-sheet`）；这里只负责内容与状态。Inspector 只停靠在右侧（与工作区文件面板一致），
 * 不再提供底部停靠与停靠切换按钮。
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  Activity,
  CircleAlert,
  Clock,
  FolderTree,
  Search,
  X,
} from 'lucide-react'
import { t } from '../i18n'
import { WorkspaceFilesPanel } from '../components/files/WorkspaceFilesPanel'
import { ScheduledTasksPanel } from '../scheduler/ScheduledTasksPanel'
import { InspectorDetail, type DetailTab } from './InspectorDetail'
import { InspectorList } from './InspectorList'
import { InspectorResizer } from './InspectorResizer'
import { clampDetailHeight, detailHeightBounds, loadDetailHeight, saveDetailHeight } from './detailHeight'
import { FILTER_LABELS, filterCounts, filterInspectorRows } from './model'
import { formatMs } from './format'
import { formatTokens } from '../usageFormat'
import { sheetMode, type LayoutMode } from './breakpoints'
import type { InspectorModel, InspectorState, TurnMeta } from './types'
import type { InspectorFilter } from './model'

export interface InspectorPanelProps {
  sessionId: string
  model: InspectorModel
  state: InspectorState
  layout: LayoutMode
  onClose: () => void
  onRetry: () => void
  /** 回合列表（最新在前）；保留以兼容旧调用。 */
  turns?: TurnMeta[]
  selectedTurnId?: string
  onSelectTurn?: (turnId: string) => void
  /** 右侧面板的当前 tab（工作区文件 / Inspector）。 */
  tab?: RightPanelTab
  onTabChange?: (tab: RightPanelTab) => void
  /** 文件 tab 的根 id，默认 `workspace`。 */
  filesRootId?: string
}

/** 右侧面板的三个 tab。 */
export type RightPanelTab = 'files' | 'inspector' | 'tasks'

const RIGHT_TABS: { id: RightPanelTab; label: string; icon: typeof Activity }[] = [
  { id: 'inspector', label: 'Trace', icon: Activity },
  { id: 'files', label: '工作区文件', icon: FolderTree },
  { id: 'tasks', label: '定时任务', icon: Clock },
]

const FILTERS: InspectorFilter[] = ['all', 'tool', 'failed', 'slow']

/** 状态 chip 文案。 */
function statusChip(state: InspectorState, model: InspectorModel): { text: string; cls: string } {
  if (state.error) return { text: t('读取失败'), cls: 'chip chip-coral' }
  if (state.loading) return { text: t('加载中…'), cls: 'chip' }
  if (model.rows.some((r) => r.status === 'running')) return { text: t('实时'), cls: 'chip' }
  if (!state.available) return { text: t('无数据'), cls: 'chip' }
  if (!state.captureEnabled) return { text: t('未开启采集'), cls: 'chip chip-amber' }
  return { text: t('历史'), cls: 'chip' }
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
  model,
  state,
  layout,
  onClose,
  onRetry,
  tab: tabProp,
  onTabChange,
  filesRootId = 'workspace',
}: InspectorPanelProps) {
  const [innerTab, setInnerTab] = useState<RightPanelTab>('inspector')
  const activeTab = tabProp ?? innerTab
  const setActiveTab = (next: RightPanelTab) => {
    if (tabProp === undefined) setInnerTab(next)
    onTabChange?.(next)
  }
  const [filter, setFilter] = useState<InspectorFilter>('all')
  const [query, setQuery] = useState('')
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [tab, setTab] = useState<DetailTab>('overview')
  const [sheetDetailOpen, setSheetDetailOpen] = useState(false)
  // 详情区高度：null = 用 CSS 默认值（双击把柄复位）。
  const [detailHeight, setDetailHeight] = useState<number | null>(() => loadDetailHeight())
  const contentRef = useRef<HTMLDivElement>(null)
  const [contentHeight, setContentHeight] = useState(0)
  // 文件 tab 首次打开时才挂载（避免每次打开面板都拉一次目录）。
  const [filesMounted, setFilesMounted] = useState(activeTab === 'files')
  useEffect(() => {
    if (activeTab === 'files') setFilesMounted(true)
  }, [activeTab])
  // 定时任务 tab 同理：首次打开才挂载，避免每次打开面板都拉一次任务列表。
  const [tasksMounted, setTasksMounted] = useState(activeTab === 'tasks')
  useEffect(() => {
    if (activeTab === 'tasks') setTasksMounted(true)
  }, [activeTab])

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
    if (sheetMode(layout)) setSheetDetailOpen(true)
  }

  const multiTurn = (model.turns?.length ?? 0) > 1

  // `.insp-content` 高度：详情区高度的 clamp 上界来源（ResizeObserver 优先）。
  useEffect(() => {
    const el = contentRef.current
    if (!el) return
    const apply = () => {
      const rect = el.getBoundingClientRect()
      setContentHeight(el.clientHeight || rect.height || 0)
    }
    apply()
    if (typeof ResizeObserver === 'undefined') {
      window.addEventListener('resize', apply)
      return () => window.removeEventListener('resize', apply)
    }
    const ro = new ResizeObserver(apply)
    ro.observe(el)
    return () => ro.disconnect()
  }, [activeTab])

  // 把显式高度写到 CSS 变量（拖拽期间由把柄直接写，避免 React 重算）
  useEffect(() => {
    const el = contentRef.current
    if (!el) return
    if (detailHeight === null) {
      el.style.removeProperty('--insp-detail-h')
      return
    }
    el.style.setProperty('--insp-detail-h', `${clampDetailHeight(detailHeight, contentHeight)}px`)
  }, [detailHeight, contentHeight, activeTab])

  const notices: string[] = []
  if (model.truncated) {
    notices.push(t('数据不完整（已截断 {n} 条）', { n: state.turnMeta?.droppedSpans ?? '—' }))
  }
  if (model.legacy) notices.push(t('旧格式 trace（已做兼容归一化）'))
  if (state.available && !state.captureEnabled) notices.push(t('当前未开启采集（历史数据）'))
  if (state.scanTruncated) notices.push(t('数据不完整（会话扫描已截断）'))

  // 窄屏全高 sheet：详情在 Inspector 内替换列表（带「返回列表」按钮）。
  const sheet = sheetMode(layout)
  const showSheetDetail = sheet && sheetDetailOpen && selectedRow !== null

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
      showTurn={multiTurn}
    />
  )
  const detailResizer = (
    <InspectorResizer
      size={clampDetailHeight(detailHeight, contentHeight)}
      contentWidth={0}
      contentHeight={contentHeight}
      bounds={detailHeightBounds(contentHeight)}
      orientation="horizontal"
      cssVar="--insp-detail-h"
      label="拖拽调整 Trace 高度"
      onResize={(next, commit) => {
        setDetailHeight(next)
        if (commit) saveDetailHeight(next)
      }}
      onReset={() => {
        setDetailHeight(null)
        saveDetailHeight(null)
      }}
      targetRef={contentRef}
    />
  )

  const detailEl = (
    <>
      {detailResizer}
      <InspectorDetail
        row={selectedRow}
        tab={tab}
        onTabChange={setTab}
        legacyHistory={Boolean(model.legacy)}
        trimmed={Boolean(model.truncated)}
      />
    </>
  )

  const tabBar = (
    <div className="insp-head-row insp-head-row-tabs">
      <div className="insp-tabs insp-panel-tabs" role="tablist" aria-label={t('右侧面板')}>
        {RIGHT_TABS.map(({ id, label, icon: Icon }) => (
          <button
            key={id}
            type="button"
            role="tab"
            id={`right-tab-${id}`}
            aria-selected={activeTab === id}
            aria-controls={`right-panel-${id}`}
            className={activeTab === id ? 'on' : ''}
            onClick={() => setActiveTab(id)}
          >
            <Icon aria-hidden="true" />
            {t(label)}
          </button>
        ))}
      </div>
      <span className="spacer" />
      <button
        type="button"
        className="icon-btn sm"
        title={t('关闭 Trace')}
        aria-label={t('关闭 Trace')}
        onClick={onClose}
      >
        <X />
      </button>
    </div>
  )

  const filesEl = (
    <div className="insp-files" role="tabpanel" id="right-panel-files" aria-labelledby="right-tab-files">
      {filesMounted && (
        <WorkspaceFilesPanel
          rootId={filesRootId}
          layoutMode={layout}
          contentWidth={0}
          contentHeight={0}
          embedded
        />
      )}
    </div>
  )

  const tasksEl = (
    <div className="insp-files" role="tabpanel" id="right-panel-tasks" aria-labelledby="right-tab-tasks">
      {tasksMounted && <ScheduledTasksPanel />}
    </div>
  )

  const inspectorEl = (    <div className="insp-pane" role="tabpanel" id="right-panel-inspector" aria-labelledby="right-tab-inspector">
      <div className="insp-head">
        <div className="insp-head-row">
          <span className="insp-title">
            <Activity aria-hidden="true" />
            Trace
          </span>
          {multiTurn ? (
            <span className="chip">
              {t('{n} 个回合', { n: model.turns?.length ?? 0 })}
            </span>
          ) : (
            state.turnMeta?.turn !== undefined && <span className="chip">Turn {state.turnMeta.turn}</span>
          )}
          <span className={statusChip(state, model).cls}>{statusChip(state, model).text}</span>
          {model.stats.tokens > 0 && (
            <span
              className="insp-tokens"
              title={`${t('Token 用量：')}${t('输入')} ${formatTokens(model.stats.promptTokens)} · ${t('输出')} ${formatTokens(model.stats.completionTokens)}`}
            >
              #{formatTokens(model.stats.tokens)} tokens
            </span>
          )}
        </div>
        <div className="insp-head-row insp-head-row-sub">
          <div className="insp-stats" role="group" aria-label={t('回合统计')}>
            {stats.map((s) => (
              <span className="insp-stat" key={s.label}>
                <span className="insp-stat-label">{s.label}</span>
                <b className={s.cls}>{s.value}</b>
              </span>
            ))}
          </div>
        </div>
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

      <div className="insp-content" ref={contentRef}>
        {showSheetDetail && selectedRow ? (
          <InspectorDetail
            row={selectedRow}
            tab={tab}
            onTabChange={setTab}
            onBack={() => setSheetDetailOpen(false)}
            legacyHistory={Boolean(model.legacy)}
            trimmed={Boolean(model.truncated)}
          />
        ) : (
          <>
            {listEl}
            {!sheet && detailEl}
          </>
        )}
      </div>
    </div>
  )

  return (
    <aside className="inspector" aria-label={t('工具调用检查器')}>
      <div className="insp-head">{tabBar}</div>
      {activeTab === 'files' ? filesEl : activeTab === 'tasks' ? tasksEl : inspectorEl}
    </aside>
  )
}
