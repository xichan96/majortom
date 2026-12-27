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
 * - image（`/api/files/raw`，适应窗口 / 原始尺寸）
 * - pdf（`/api/files/raw` 内嵌）
 * - yaml / toml（结构化树）
 * - 代码 / 其余文本（按扩展名语法高亮，否则等宽纯文本）
 */
import { useMemo, useState } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { t } from '../../i18n'
import { renderMarkdown } from '../../markdown'
import {
  highlightLangFor,
  highlightLine,
  htmlPreviewSrcdoc,
  parseStructuredTree,
  previewKindFor,
  splitFrontmatter,
  type JsonNode,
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

function HtmlPreview({ content, baseHref }: { content: string; baseHref?: string }) {
  const [showSource, setShowSource] = useState(false)
  const srcdoc = useMemo(() => htmlPreviewSrcdoc(content, baseHref), [content, baseHref])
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

function ImagePreview({ name, rawUrl }: { name: string; rawUrl?: string }) {
  const [zoom, setZoom] = useState(false)
  if (!rawUrl) {
    return <div className="md-body file-preview-image"><div className="field-hint">{t('无法预览图片')}</div></div>
  }
  return (
    <div className={`md-body file-preview-image${zoom ? ' is-zoom' : ''}`}>
      <div className="preview-tabs">
        <button
          type="button"
          className={`preview-tab${!zoom ? ' active' : ''}`}
          aria-pressed={!zoom}
          onClick={() => setZoom(false)}
        >
          {t('适应窗口')}
        </button>
        <button
          type="button"
          className={`preview-tab${zoom ? ' active' : ''}`}
          aria-pressed={zoom}
          onClick={() => setZoom(true)}
        >
          {t('原始尺寸')}
        </button>
      </div>
      <img src={rawUrl} alt={name} />
    </div>
  )
}

function PdfPreview({ name, rawUrl }: { name: string; rawUrl?: string }) {
  if (!rawUrl) {
    return <div className="md-body file-preview-empty">{t('无法预览 PDF')}</div>
  }
  return (
    <div className="pdf-preview">
      <iframe className="pdf-preview-frame" title={name} src={rawUrl} />
    </div>
  )
}

/** 代码 / 纯文本：有语言时按行高亮，否则等宽纯文本。 */
function CodePreview({ name, content }: { name: string; content: string }) {
  const lang = useMemo(() => highlightLangFor(name), [name])
  const lines = useMemo(() => content.replace(/\r\n/g, '\n').split('\n'), [content])
  if (!lang) {
    return (
      <div className="md-body">
        <pre className="file-preview-text">{content}</pre>
      </div>
    )
  }
  return (
    <div className="md-body">
      <pre className="file-preview-text code-highlight" data-lang={lang}>
        {lines.map((line, i) => (
          <span className="code-line" key={i}>
            {highlightLine(line, lang).map((tok, j) =>
              tok.cls ? (
                <span className={tok.cls} key={j}>
                  {tok.text}
                </span>
              ) : (
                <span key={j}>{tok.text}</span>
              ),
            )}
            {'\n'}
          </span>
        ))}
      </pre>
    </div>
  )
}

/** YAML / TOML：复用 JSON 树组件。 */
function StructuredPreview({ name, content }: { name: string; content: string }) {
  const parsed = useMemo(() => parseStructuredTree(name, content), [name, content])
  if (parsed.error || !parsed.root) {
    return (
      <div className="json-preview">
        <div className="json-state error" role="alert">
          <strong>{t('解析失败')}</strong>
          <div className="json-state-desc">{parsed.error}</div>
        </div>
      </div>
    )
  }
  return (
    <div className="json-preview" role="tree" aria-label={t('结构化配置')}>
      <StructuredNode node={parsed.root} depth={0} />
    </div>
  )
}

function StructuredNode({ node, depth }: { node: JsonNode; depth: number }) {
  const expandable = node.type === 'object' || node.type === 'array'
  const [open, setOpen] = useState(depth < 2)
  const label = node.key === '' ? t('（根）') : node.key
  const summary = expandable
    ? node.type === 'array'
      ? `[${node.count ?? 0}]`
      : `{${node.count ?? 0}}`
    : node.value
  return (
    <div className="json-node">
      <div
        className="json-row"
        style={{ paddingLeft: 6 + depth * 12 }}
        role={expandable ? 'button' : undefined}
        tabIndex={expandable ? 0 : undefined}
        aria-expanded={expandable ? open : undefined}
        onClick={() => expandable && setOpen((v) => !v)}
        onKeyDown={(e) => {
          if (!expandable) return
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault()
            setOpen((v) => !v)
          }
        }}
      >
        {expandable ? (
          open ? <ChevronDown size={12} /> : <ChevronRight size={12} />
        ) : (
          <span className="json-dot" aria-hidden="true" />
        )}
        <span className="json-key">{label}</span>
        <span className={`json-val json-val-${node.type}`}>{summary}</span>
      </div>
      {expandable && open && node.children && (
        <div className="json-children">
          {node.children.map((child, i) => (
            <StructuredNode key={`${child.key}-${i}`} node={child} depth={depth + 1} />
          ))}
        </div>
      )}
    </div>
  )
}

export interface FilePreviewProps {
  /** 文件名（决定渲染方式）。 */
  name: string
  /** 文件内容（`/api/files/read` 的 `content`）。 */
  content: string
  /** 图片 / PDF 等二进制文件的原始内容地址（`/api/files/raw?root=&path=`）。 */
  rawUrl?: string
  /** HTML 预览的 `<base href>`：文件所在目录的 raw 地址，用于解析同目录资源。 */
  baseHref?: string
  className?: string
}

/** 按文件类型渲染预览内容。 */
export function FilePreview({ name, content, rawUrl, baseHref, className }: FilePreviewProps) {
  const kind: PreviewKind = previewKindFor(name)
  const cls = className ? ` ${className}` : ''

  switch (kind) {
    case 'image':
      return (
        <div className={`md-body file-preview-image${cls}`}>
          <ImagePreview name={name} rawUrl={rawUrl} />
        </div>
      )
    case 'pdf':
      return (
        <div className={cls.trim()}>
          <PdfPreview name={name} rawUrl={rawUrl} />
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
    case 'yaml':
      return (
        <div className={cls.trim()}>
          <StructuredPreview name={name} content={content} />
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
          <HtmlPreview content={content} baseHref={baseHref} />
        </div>
      )
    default:
      return (
        <div className={cls.trim()}>
          <CodePreview name={name} content={content} />
        </div>
      )
  }
}
