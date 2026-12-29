/**
 * Inspector 详情面板（§2.2 / §5.6）：概览 / 参数 / 结果。
 *
 * - 标题：选中项名称、目标、标签页（role=tablist/tab + aria-selected）、复制按钮。
 * - 概览：类型、开始、耗时、状态；阶段耗时条；结束时间、大小 / 用量。
 * - 参数 / 结果：复用 `ToolArgsView` / `ToolResultView` 的可读摘要与 JSON 格式化；
 *   无法关联时显示「未记录 / 历史已裁剪，无法关联」，不猜测。
 * - 复制按钮复制当前标签内容，短暂「已复制」提示并 `aria-live` 宣告。
 * - sheet 模式（medium / narrow 底部停靠）带「返回列表」按钮。
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { ArrowLeft, Check, Copy } from 'lucide-react'
import { t } from '../i18n'
import { ToolArgsView, ToolResultView } from '../components/ToolContentView'
import { formatMs, formatOffsetMs, phaseBarPct } from './format'
import type { InspectorRow } from './types'

export type DetailTab = 'overview' | 'args' | 'result'

const TABS: { key: DetailTab; label: string }[] = [
  { key: 'overview', label: '概览' },
  { key: 'args', label: '参数' },
  { key: 'result', label: '结果' },
]

const KIND_LABELS: Record<InspectorRow['kind'], string> = {
  llm: 'LLM',
  tool: '工具',
  approval: '审批',
  mcp: 'MCP',
}

const STATUS_LABELS: Record<InspectorRow['status'], string> = {
  ok: '成功',
  error: '失败',
  running: '进行中',
  cancelled: '已中断',
}

export interface InspectorDetailProps {
  row: InspectorRow | null
  tab: DetailTab
  onTabChange: (tab: DetailTab) => void
  /** sheet 模式：返回列表。 */
  onBack?: () => void
  /** 该行是否缺少回合标识（历史无 turn_id）。 */
  legacyHistory?: boolean
  /** 该行是否被裁剪导致无法关联。 */
  trimmed?: boolean
}

/** 复制当前标签内容（概览复制摘要，参数/结果复制原文）。 */
export function detailCopyText(row: InspectorRow | null, tab: DetailTab): string {
  if (!row) return ''
  if (tab === 'args') return row.args ?? ''
  if (tab === 'result') return row.content ?? ''
  return `${row.name} · ${row.target} · ${formatMs(row.durationMs)}`
}

export function InspectorDetail({
  row,
  tab,
  onTabChange,
  onBack,
  legacyHistory = false,
  trimmed = false,
}: InspectorDetailProps) {
  const [copied, setCopied] = useState(false)
  const timer = useRef<number | null>(null)

  useEffect(
    () => () => {
      if (timer.current !== null) window.clearTimeout(timer.current)
    },
    [],
  )

  // 切换选中行时回到概览由父组件负责；这里只保证复制提示复位
  useEffect(() => {
    setCopied(false)
  }, [row?.id, tab])

  const copyText = useMemo(() => detailCopyText(row, tab), [row, tab])

  const copy = async () => {
    if (!copyText) return
    try {
      await navigator.clipboard.writeText(copyText)
      setCopied(true)
      if (timer.current !== null) window.clearTimeout(timer.current)
      timer.current = window.setTimeout(() => setCopied(false), 1200)
    } catch {
      /* 剪贴板不可用：保持按钮无反馈 */
    }
  }

  if (!row) {
    return (
      <div className="insp-detail">
        <div className="insp-detail-empty">{t('选择一条记录查看参数、结果与耗时拆解')}</div>
      </div>
    )
  }

  const maxPhase = Math.max(1, ...row.phases.map((p) => p.ms))
  const failed = row.status === 'error'

  return (
    <div className="insp-detail">
      <div className="insp-detail-head">
        {onBack && (
          <button
            type="button"
            className="icon-btn sm insp-back"
            onClick={onBack}
            title={t('返回列表')}
            aria-label={t('返回列表')}
          >
            <ArrowLeft />
          </button>
        )}
        <span className={`insp-kind-dot k-${row.kind}`} title={t(KIND_LABELS[row.kind])} />
        <strong className="insp-detail-name">{row.name}</strong>
        {row.background && (
          <span className="insp-bg-badge" title={t('后台任务')}>
            {t('后台')}
          </span>
        )}
        <span className={`insp-turn-tag t-${row.turnIndex}`} title={row.turnId}>
          {row.turnLabel}
        </span>
        <span className="insp-detail-target" title={row.target}>
          {row.target}
        </span>
        <span className="spacer" />
        <div className="insp-tabs" role="tablist" aria-label={t('详情标签')}>
          {TABS.map((tabItem) => (
            <button
              key={tabItem.key}
              type="button"
              role="tab"
              aria-selected={tab === tabItem.key}
              className={tab === tabItem.key ? 'on' : ''}
              onClick={() => onTabChange(tabItem.key)}
            >
              {t(tabItem.label)}
            </button>
          ))}
        </div>
        <button
          type="button"
          className={`agent-tool-copy${copied ? ' is-copied' : ''}`}
          onClick={() => void copy()}
          aria-label={copied ? t('已复制') : t('复制当前内容')}
          title={copied ? t('已复制') : t('复制当前内容')}
        >
          {copied ? <Check /> : <Copy />}
        </button>
      </div>
      <span className="insp-copy-live" aria-live="polite">
        {copied ? t('已复制') : ''}
      </span>
      <div className="insp-detail-body" role="tabpanel">
        {tab === 'overview' && (
          <>
            <div className="insp-dgrid">
              <div className="insp-dstat">
                <span>{t('类型')}</span>
                <b>{t(KIND_LABELS[row.kind])}</b>
              </div>
              <div className="insp-dstat">
                <span>{t('开始')}</span>
                <b>{formatOffsetMs(row.startMs)}</b>
              </div>
              <div className="insp-dstat">
                <span>{t('耗时')}</span>
                <b>{formatMs(row.durationMs)}</b>
              </div>
              <div className="insp-dstat">
                <span>{t('状态')}</span>
                <b className={failed ? 'is-failed' : ''}>{t(STATUS_LABELS[row.status])}</b>
              </div>
            </div>
            <div className="insp-section-title">{t('耗时拆解')}</div>
            {row.phases.length === 0 ? (
              <div className="insp-muted">{t('无阶段数据')}</div>
            ) : (
              row.phases.map((p) => (
                <div className="insp-phase" key={p.label}>
                  <span className="insp-phase-label">{t(p.label)}</span>
                  <div className="insp-pbar">
                    <i
                      className={`tone-${p.tone}`}
                      style={{ width: `${phaseBarPct(p.ms, maxPhase)}%` }}
                    />
                  </div>
                  <span className="insp-phase-value">{formatMs(p.ms)}</span>
                </div>
              ))
            )}
            <div className="insp-section-title insp-section-gap">{t('附加信息')}</div>
            <div className="insp-dgrid insp-dgrid-2">
              <div className="insp-dstat">
                <span>{t('结束')}</span>
                <b>{formatOffsetMs(row.startMs + row.durationMs)}</b>
              </div>
              <div className="insp-dstat">
                <span>{t('大小 / 用量')}</span>
                <b>{row.sizeLabel || '—'}</b>
              </div>
            </div>
            {row.tokens && (
              <div className="insp-dgrid insp-dgrid-2 insp-section-gap">
                <div className="insp-dstat">
                  <span>{t('输入 tokens')}</span>
                  <b>{row.tokens.prompt ?? '—'}</b>
                </div>
                <div className="insp-dstat">
                  <span>{t('输出 tokens')}</span>
                  <b>{row.tokens.completion ?? '—'}</b>
                </div>
              </div>
            )}
          </>
        )}
        {tab === 'args' && (
          <div className="insp-code">
            {row.args ? (
              <ToolArgsView toolName={row.name} raw={row.args} />
            ) : (
              <div className="insp-muted">{unlinkedText(legacyHistory, trimmed, t('参数'))}</div>
            )}
          </div>
        )}
        {tab === 'result' && (
          <div className="insp-code">
            {row.content ? (
              <ToolResultView raw={row.content} failed={failed} />
            ) : (
              <div className="insp-muted">{unlinkedText(legacyHistory, trimmed, t('结果'))}</div>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

/** 无法关联时的提示文案（不猜测）。 */
export function unlinkedText(legacyHistory: boolean, trimmed: boolean, what: string): string {
  if (legacyHistory) return t('历史记录缺少回合标识，无法关联{what}', { what })
  if (trimmed) return t('历史已裁剪，无法关联{what}', { what })
  return t('未记录{what}', { what })
}
