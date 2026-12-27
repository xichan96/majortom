/**
 * 文件 diff 视图。
 *
 * 数据来自 `/api/files/diff`（HEAD 全文 + 工作区全文），逐行比较在
 * `frontend/src/files/diff.ts` 里做。展示固定为统一视图：`-` / `+` 前缀的单列。
 *
 * 参照 dinotty 的 git-file-diff 视图：不做 unified patch 解析，直接渲染两版全文。
 */
import { useMemo } from 'react'
import { t } from '../../i18n'
import {
  diffLines,
  diffStats,
  toHunks,
  type DiffLine,
} from '../../files/diff'
import type { FileDiff } from '../../types'

export interface FileDiffViewProps {
  diff: FileDiff
  className?: string
}

/** 统一视图里一行的前缀符号。 */
function marker(kind: DiffLine['kind']): string {
  if (kind === 'add') return '+'
  if (kind === 'del') return '-'
  return ' '
}

/** 统一视图：`-` / `+` 单列，带行号。 */
function UnifiedDiff({ lines }: { lines: DiffLine[] }) {
  return (
    <div className="diff-unified" role="table" aria-label={t('统一视图')}>
      {lines.map((line, i) => (
        <div className={`diff-row diff-row-${line.kind}`} role="row" key={i}>
          <span className="diff-no" role="cell">{line.oldNo ?? ''}</span>
          <span className="diff-no" role="cell">{line.newNo ?? ''}</span>
          <span className="diff-marker" role="cell" aria-hidden="true">{marker(line.kind)}</span>
          <span className="diff-text" role="cell">{line.text || ' '}</span>
        </div>
      ))}
    </div>
  )
}

/** 文件 diff 视图：头部统计 + 差异内容。 */
export function FileDiffView({ diff, className }: FileDiffViewProps) {
  const { original, current } = diff
  const lines = useMemo(() => diffLines(original, current), [original, current])
  const stats = useMemo(() => diffStats(lines), [lines])
  const hunks = useMemo(() => toHunks(lines), [lines])
  const cls = className ? ` ${className}` : ''

  if (!diff.is_git_repo) {
    return (
      <div className={`diff-view diff-view-empty${cls}`}>
        <div className="md-body file-preview-empty">{t('当前目录不在 git 仓库内，无法比较差异')}</div>
      </div>
    )
  }

  if (!diff.changed) {
    return (
      <div className={`diff-view diff-view-empty${cls}`}>
        <div className="md-body file-preview-empty">{t('该文件与 HEAD 一致，没有差异')}</div>
      </div>
    )
  }

  return (
    <div className={`diff-view${cls}`}>
      <div className="diff-head">
        <span className="diff-stat diff-stat-add">+{stats.additions}</span>
        <span className="diff-stat diff-stat-del">-{stats.deletions}</span>
        {diff.added && <span className="chip chip-amber">{t('新增文件')}</span>}
        {diff.deleted && <span className="chip chip-coral">{t('已删除')}</span>}
        {diff.truncated && <span className="chip">{t('内容已截断')}</span>}
        <span className="spacer" />
      </div>

      {hunks.length === 0 ? (
        <div className="md-body file-preview-empty">{t('没有可显示的差异')}</div>
      ) : (
        <UnifiedDiff lines={lines} />
      )}
    </div>
  )
}
