/**
 * Jupyter Notebook（.ipynb）预览。
 *
 * 对应 dinotty 的 `IpynbPreview.vue`：按顺序渲染 markdown / code / raw 单元，
 * code 单元带执行序号与输出（stream / error / image / html / json / text）。
 * 解析逻辑在 `files/preview.ts`，这里只负责渲染；不执行任何代码。
 */
import { useMemo } from 'react'
import { t } from '../../i18n'
import { renderMarkdown } from '../../markdown'
import {
  fallbackText,
  imageDataUrl,
  outputText,
  parseIpynb,
  svgOutputText,
  textOf,
  type IpynbCell,
  type IpynbOutput,
} from '../../files/preview'

/** 只保留安全标签的极简 HTML 消毒（notebook 输出可能带脚本）。 */
function sanitizeHtml(html: string): string {
  return html
    .replace(/<script[\s\S]*?<\/script>/gi, '')
    .replace(/<iframe[\s\S]*?<\/iframe>/gi, '')
    .replace(/\son\w+\s*=\s*"[^"]*"/gi, '')
    .replace(/\son\w+\s*=\s*'[^']*'/gi, '')
    .replace(/javascript:/gi, '')
}

function OutputView({ output }: { output: IpynbOutput }) {
  if (output.kind === 'stream' || output.kind === 'error') {
    return (
      <pre className={`ipynb-output-text${output.kind === 'error' ? ' is-error' : ''}`}>
        {outputText(output)}
      </pre>
    )
  }

  const image = imageDataUrl(output)
  if (image) return <img className="ipynb-output-image" src={image} alt={t('单元输出')} />

  const svg = svgOutputText(output)
  if (svg) {
    return (
      <div
        className="ipynb-output-html"
        dangerouslySetInnerHTML={{ __html: sanitizeHtml(svg) }}
      />
    )
  }

  if (output.mime === 'text/html') {
    return (
      <div
        className="ipynb-output-html"
        dangerouslySetInnerHTML={{ __html: sanitizeHtml(textOf(output.data)) }}
      />
    )
  }

  const text = fallbackText(output)
  if (!text) return null
  return <pre className="ipynb-output-text">{text}</pre>
}

function CellView({ cell, index }: { cell: IpynbCell; index: number }) {
  if (cell.type === 'markdown') {
    return (
      <div className="ipynb-cell ipynb-cell-md">
        <div
          className="md-body"
          dangerouslySetInnerHTML={{ __html: renderMarkdown(cell.source) }}
        />
      </div>
    )
  }

  return (
    <div className="ipynb-cell ipynb-cell-code">
      <div className="ipynb-cell-head">
        <span className="ipynb-prompt">
          [{cell.executionCount ?? ' '}]
        </span>
        <span className="ipynb-cell-lang">{cell.language || `cell ${index + 1}`}</span>
      </div>
      <pre className="ipynb-source">{cell.source}</pre>
      {cell.outputs.length > 0 && (
        <div className="ipynb-outputs">
          {cell.outputs.map((output, i) => (
            <OutputView key={i} output={output} />
          ))}
        </div>
      )}
    </div>
  )
}

export function IpynbPreview({ content }: { content: string }) {
  const parsed = useMemo(() => parseIpynb(content), [content])

  if (parsed.status !== 'ok') {
    return (
      <div className="ipynb-preview">
        <div className="json-state error" role="alert">
          <strong>{t('Notebook 解析失败')}</strong>
          <div className="json-state-desc">{parsed.error}</div>
        </div>
      </div>
    )
  }

  return (
    <div className="ipynb-preview">
      {parsed.cells.length === 0 && <div className="field-hint">{t('（空 Notebook）')}</div>}
      {parsed.cells.map((cell, i) => (
        <CellView key={i} cell={cell} index={i} />
      ))}
    </div>
  )
}
