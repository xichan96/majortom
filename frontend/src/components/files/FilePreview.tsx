/**
 * 文件预览分发器。
 *
 * 参照 dinotty 的 `FilePreviewContent.vue`：按文件名决定渲染方式，内容由调用方
 * 通过 `/api/files/read` 拿到。支持类型：
 * - markdown（frontmatter 表格 + 正文，带复制代码按钮）
 * - json（可折叠树）
 * - csv / tsv（表格 + 搜索 + 分页）
 * - ipynb（单元与输出）
 * - log（按级别着色 + 搜索）
 * - svg（渲染源码）
 * - html（沙箱 iframe 预览）
 * - image（`/api/files/raw`）
 * - 其余按等宽纯文本展示
 */
import { useMemo, useState } from 'react'
import { t } from '../../i18n'
import { renderMarkdown } from '../../markdown'
import {
  htmlPreviewSrcdoc,
  previewKindFor,
  splitFrontmatter,
  type PreviewKind,
} from '../../files/preview'
import { CsvPreview } from './CsvPreview'
import { IpynbPreview } from './IpynbPreview'
import { JsonPreview } from './JsonPreview'
import { LogPreview } from './LogPreview'

/** 人类可读大小：B / KB / MB。 */
export function formatSize(n: number): string {
  if (!n || n < 0) return ''
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

/** 复制按钮的点击处理（Markdown 代码块）。 */
function onCopyCodeClick(e: React.MouseEvent<HTMLDivElement>) {
  const btn = (e.target as HTMLElement).closest('[data-copy-code]') as HTMLButtonElement | null
  if (!btn) return
  const code = btn.closest('.codeblock')?.querySelector('pre')?.textContent ?? ''
  void navigator.clipboard?.writeText(code).then(() => {
    const prev = btn.textContent
    btn.textContent = t('已复制')
    setTimeout(() => {
      if (btn.isConnected) btn.textContent = prev
    }, 1500)
  })
}

function MarkdownPreview({ content }: { content: string }) {
  const { meta, body } = splitFrontmatter(content)
  const html = useMemo(() => renderMarkdown(body), [body])
  return (
    <div className="md-body" onClick={onCopyCodeClick}>
      {meta.length > 0 && (
        <table className="fm-table">
          <tbody>
            {meta.map(([k, v]) => (
              <tr key={k}>
                <th>{k}</th>
                <td>{v}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <div dangerouslySetInnerHTML={{ __html: html }} />
    </div>
  )
}

function HtmlPreview({ content }: { content: string }) {
  const [showSource, setShowSource] = useState(false)
  const srcdoc = useMemo(() => htmlPreviewSrcdoc(content), [content])
  return (
    <div className="html-preview">
      <div className="preview-tabs">
        <button
          type="button"
          className={`preview-tab${showSource ? ' active' : ''}`}
          aria-pressed={showSource}
          onClick={() => setShowSource(true)}
        >
          {t('源码')}
        </button>
        <button
          type="button"
          className={`preview-tab${!showSource ? ' active' : ''}`}
          aria-pressed={!showSource}
          onClick={() => setShowSource(false)}
        >
          {t('预览')}
        </button>
      </div>
      {showSource ? (
        <pre className="file-preview-text">{content}</pre>
      ) : (
        <iframe className="html-preview-frame" title={t('HTML 预览')} sandbox="allow-scripts" srcDoc={srcdoc} />
      )}
    </div>
  )
}

function SvgPreview({ content }: { content: string }) {
  const [showSource, setShowSource] = useState(false)
  return (
    <div className="svg-preview">
      <div className="preview-tabs">
        <button
          type="button"
          className={`preview-tab${!showSource ? ' active' : ''}`}
          aria-pressed={!showSource}
          onClick={() => setShowSource(false)}
        >
          {t('预览')}
        </button>
        <button
          type="button"
          className={`preview-tab${showSource ? ' active' : ''}`}
          aria-pressed={showSource}
          onClick={() => setShowSource(true)}
        >
          {t('源码')}
        </button>
      </div>
      {showSource ? (
        <pre className="file-preview-text">{content}</pre>
      ) : (
        <div className="svg-preview-body" dangerouslySetInnerHTML={{ __html: content }} />
      )}
    </div>
  )
}

export interface FilePreviewProps {
  /** 文件名（决定渲染方式）。 */
  name: string
  /** 文件内容（`/api/files/read` 的 `content`）。 */
  content: string
  /** 图片文件的原始内容地址（`/api/files/raw?root=&path=`）。 */
  rawUrl?: string
  className?: string
}

/** 按文件类型渲染预览内容。 */
export function FilePreview({ name, content, rawUrl, className }: FilePreviewProps) {
  const kind: PreviewKind = previewKindFor(name)
  const cls = className ? ` ${className}` : ''

  switch (kind) {
    case 'image':
      return (
        <div className={`md-body file-preview-image${cls}`}>
          {rawUrl ? <img src={rawUrl} alt={name} /> : <div className="field-hint">{t('无法预览图片')}</div>}
        </div>
      )
    case 'markdown':
      return (
        <div className={cls.trim()}>
          <MarkdownPreview content={content} />
        </div>
      )
    case 'json':
      return (
        <div className={cls.trim()}>
          <JsonPreview content={content} />
        </div>
      )
    case 'csv':
      return (
        <div className={cls.trim()}>
          <CsvPreview content={content} name={name} />
        </div>
      )
    case 'ipynb':
      return (
        <div className={cls.trim()}>
          <IpynbPreview content={content} />
        </div>
      )
    case 'log':
      return (
        <div className={cls.trim()}>
          <LogPreview content={content} />
        </div>
      )
    case 'svg':
      return (
        <div className={cls.trim()}>
          <SvgPreview content={content} />
        </div>
      )
    case 'html':
      return (
        <div className={cls.trim()}>
          <HtmlPreview content={content} />
        </div>
      )
    default:
      return (
        <div className={`md-body${cls}`}>
          <pre className="file-preview-text">{content}</pre>
        </div>
      )
  }
}
