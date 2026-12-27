/**
 * CSV / TSV 表格预览。
 *
 * 行为对齐 dinotty 的 `CsvPreview.vue`：工具栏（行列统计 / 搜索 / 首行表头开关 /
 * 隐藏列）、分页表格。数据解析复用 `files/preview.ts` 的纯函数。
 */
import { useMemo, useState } from 'react'
import { ChevronLeft, ChevronRight, Table2 } from 'lucide-react'
import { t } from '../../i18n'
import { detectCsvDelimiter, parseCsvText } from '../../files/preview'

const PAGE_SIZE = 100

export function CsvPreview({ content, name }: { content: string; name: string }) {
  const [search, setSearch] = useState('')
  const [firstRowHeader, setFirstRowHeader] = useState(true)
  const [page, setPage] = useState(0)

  const rows = useMemo(() => {
    const delimiter = detectCsvDelimiter(content, name)
    return parseCsvText(content, delimiter)
  }, [content, name])

  const header = firstRowHeader ? rows[0] : undefined
  const bodyRows = firstRowHeader ? rows.slice(1) : rows
  const columnCount = rows.reduce((max, row) => Math.max(max, row.length), 0)

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return bodyRows
    return bodyRows.filter((row) => row.some((cell) => cell.toLowerCase().includes(q)))
  }, [bodyRows, search])

  const pageCount = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE))
  const current = Math.min(page, pageCount - 1)
  const visible = filtered.slice(current * PAGE_SIZE, current * PAGE_SIZE + PAGE_SIZE)

  return (
    <div className="csv-preview">
      <div className="csv-toolbar">
        <span className="csv-summary">
          <Table2 size={13} aria-hidden="true" />
          {t('{rows} 行', { rows: filtered.length })}
          <span className="csv-sep">·</span>
          {t('{cols} 列', { cols: columnCount })}
        </span>
        <input
          className="csv-search"
          type="search"
          value={search}
          placeholder={t('搜索表格')}
          aria-label={t('搜索表格')}
          onChange={(e) => {
            setSearch(e.target.value)
            setPage(0)
          }}
        />
        <label className="csv-header-toggle">
          <input
            type="checkbox"
            checked={firstRowHeader}
            onChange={(e) => {
              setFirstRowHeader(e.target.checked)
              setPage(0)
            }}
          />
          <span>{t('首行为表头')}</span>
        </label>
      </div>

      <div className="csv-table-wrap">
        <table className="csv-table">
          {header && (
            <thead>
              <tr>
                {Array.from({ length: columnCount }, (_, i) => (
                  <th key={i}>{header[i] ?? ''}</th>
                ))}
              </tr>
            </thead>
          )}
          <tbody>
            {visible.map((row, r) => (
              <tr key={current * PAGE_SIZE + r}>
                {Array.from({ length: columnCount }, (_, i) => (
                  <td key={i}>{row[i] ?? ''}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
        {visible.length === 0 && <div className="csv-empty">{t('没有匹配的行')}</div>}
      </div>

      {pageCount > 1 && (
        <div className="csv-pager">
          <button
            type="button"
            className="icon-btn sm"
            disabled={current === 0}
            aria-label={t('上一页')}
            onClick={() => setPage(current - 1)}
          >
            <ChevronLeft size={13} />
          </button>
          <span>
            {current + 1} / {pageCount}
          </span>
          <button
            type="button"
            className="icon-btn sm"
            disabled={current >= pageCount - 1}
            aria-label={t('下一页')}
            onClick={() => setPage(current + 1)}
          >
            <ChevronRight size={13} />
          </button>
        </div>
      )}
    </div>
  )
}
