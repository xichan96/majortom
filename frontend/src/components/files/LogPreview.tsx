/**
 * 日志预览：按级别着色，支持搜索过滤与「只看错误」。
 *
 * 对应 dinotty 的 `LogPreview.vue`（只保留只读查看部分，不含 tail 跟随）。
 */
import { useMemo, useState } from 'react'
import { t } from '../../i18n'
import { logLineLevel } from '../../files/preview'

/** 单次渲染的行数上限，超出后提示截断。 */
const MAX_LINES = 5000

export function LogPreview({ content }: { content: string }) {
  const [search, setSearch] = useState('')
  const [errorsOnly, setErrorsOnly] = useState(false)

  const lines = useMemo(() => {
    const all = content.replace(/\r\n/g, '\n').split('\n')
    return all.length > MAX_LINES ? all.slice(0, MAX_LINES) : all
  }, [content])

  const truncated = content.replace(/\r\n/g, '\n').split('\n').length > MAX_LINES

  const visible = useMemo(() => {
    const q = search.trim().toLowerCase()
    return lines.filter((line) => {
      if (errorsOnly && logLineLevel(line) !== 'error') return false
      if (q && !line.toLowerCase().includes(q)) return false
      return true
    })
  }, [lines, search, errorsOnly])

  return (
    <div className="log-preview">
      <div className="log-toolbar">
        <span className="log-status">
          {t('{n} 行', { n: visible.length })}
          {truncated && ` · ${t('已截断')}`}
        </span>
        <input
          className="csv-search"
          type="search"
          value={search}
          placeholder={t('搜索日志')}
          aria-label={t('搜索日志')}
          onChange={(e) => setSearch(e.target.value)}
        />
        <label className="csv-header-toggle">
          <input
            type="checkbox"
            checked={errorsOnly}
            onChange={(e) => setErrorsOnly(e.target.checked)}
          />
          <span>{t('只看错误')}</span>
        </label>
      </div>
      <div className="log-lines">
        {visible.map((line, i) => (
          <div key={i} className={`log-line log-${logLineLevel(line)}`}>
            {line || ' '}
          </div>
        ))}
        {visible.length === 0 && <div className="field-hint">{t('没有匹配的日志')}</div>}
      </div>
    </div>
  )
}
