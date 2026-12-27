/**
 * 工具参数 / 结果的正文渲染（移植自 dojo `ToolContentView.tsx`）。
 *
 * - 参数：高频工具走 `summarizeToolArgs` 的可读摘要，其余走 JSON 格式化。
 * - 结果：JSON 美化 + 高亮 + 超长预览折叠；纯文本保持等宽，错误行标红。
 *
 * 复制/换行是每个 section 自己的 toolbar，和标签同一行。
 */
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Check, Copy, WrapText } from 'lucide-react'
import { t } from '../i18n'
import { FileIcon, FolderIcon } from './FileIcon'
import {
  describeArgs,
  describeResult,
  formatBytes,
  isErrorLine,
  parseJsonObjectOrArray,
  summarizeToolArgs,
  tokenizeJson,
} from '../toolFormat'

/** 超过这个行数的 JSON 默认只渲染前 200 行（复制仍是完整内容）。 */
const MAX_PREVIEW_LINES = 200

function CopyButton({ text, label }: { text: string; label: string }) {
  const [copied, setCopied] = useState(false)
  const timer = useRef<number | null>(null)

  useEffect(
    () => () => {
      if (timer.current !== null) window.clearTimeout(timer.current)
    },
    [],
  )

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(true)
      if (timer.current !== null) window.clearTimeout(timer.current)
      timer.current = window.setTimeout(() => setCopied(false), 1200)
    } catch {
      // 剪贴板不可用（非安全上下文/权限被拒）：保持按钮无反馈，不弹错误打断阅读。
    }
  }

  return (
    <button
      type="button"
      className={`agent-tool-copy ${copied ? 'is-copied' : ''}`}
      aria-label={copied ? t('已复制') : t('复制{what}', { what: label })}
      title={copied ? t('已复制') : t('复制{what}', { what: label })}
      onClick={() => void copy()}
    >
      {copied ? <Check /> : <Copy />}
    </button>
  )
}

function SectionHead({
  label,
  meta,
  actions,
}: {
  label: string
  meta?: string
  actions?: ReactNode
}) {
  return (
    <div className="agent-tool-section-head">
      <span className="agent-tool-label">{label}</span>
      {meta && <span className="agent-tool-meta">{meta}</span>}
      <span className="spacer" />
      {actions}
    </div>
  )
}

function plainTextNodes(text: string): ReactNode {
  const lines = text.split('\n')
  return lines.map((line, index) => (
    <span key={index} className={isErrorLine(line) ? 'agent-tool-line-error' : undefined}>
      {line}
      {index < lines.length - 1 ? '\n' : ''}
    </span>
  ))
}

/** JSON 美化块：高亮、限高滚动、换行开关、超长折叠。 */
function JsonBlock({ raw }: { raw: string }) {
  const parsed = useMemo(() => parseJsonObjectOrArray(raw), [raw])
  const [wrap, setWrap] = useState(false)
  const [expanded, setExpanded] = useState(false)

  const lines = useMemo(() => (parsed ? parsed.pretty.split('\n') : []), [parsed])
  const truncated = Boolean(parsed) && !expanded && lines.length > MAX_PREVIEW_LINES
  const shown = truncated ? lines.slice(0, MAX_PREVIEW_LINES).join('\n') : parsed?.pretty ?? raw
  const tokens = useMemo(() => (parsed ? tokenizeJson(shown) : []), [parsed, shown])

  if (!parsed) {
    return <pre className="agent-tool-pre agent-tool-text">{plainTextNodes(raw)}</pre>
  }

  return (
    <>
      <pre className={`agent-tool-pre agent-tool-json ${wrap ? 'is-wrap' : ''}`}>
        {tokens.map((token, index) =>
          token.kind === 'plain' ? (
            <span key={index}>{token.text}</span>
          ) : (
            <span key={index} className={`tok-${token.kind}`}>
              {token.text}
            </span>
          ),
        )}
      </pre>
      <div className="agent-tool-foot">
        {truncated && (
          <button type="button" onClick={() => setExpanded(true)}>
            {t('显示全部（共 {n} 行）', { n: lines.length })}
          </button>
        )}
        {!truncated && expanded && (
          <button type="button" onClick={() => setExpanded(false)}>
            {t('收起')}
          </button>
        )}
        <button
          type="button"
          className={`agent-tool-wrap ${wrap ? 'is-on' : ''}`}
          aria-label={wrap ? t('不自动换行') : t('自动换行')}
          title={wrap ? t('不自动换行') : t('自动换行')}
          onClick={() => setWrap((value) => !value)}
        >
          <WrapText />
        </button>
      </div>
    </>
  )
}

/** 参数：已知工具用键值摘要，其余用格式化 JSON。 */
export function ToolArgsView({ toolName, raw }: { toolName: string; raw: string }) {
  const summary = useMemo(() => summarizeToolArgs(toolName, raw), [toolName, raw])
  const copyText = useMemo(() => parseJsonObjectOrArray(raw)?.pretty ?? raw, [raw])

  return (
    <div className="agent-tool-section">
      <SectionHead
        label={t('参数')}
        meta={describeArgs(raw)}
        actions={<CopyButton text={copyText} label={t('参数')} />}
      />
      {summary ? (
        <div className="agent-tool-args">
          {summary.command && (
            <pre className="agent-tool-pre agent-tool-command">{summary.command}</pre>
          )}
          {summary.primary && (
            <div className="agent-tool-primary">
              <span className="agent-tool-kv-label">{summary.primary.label}</span>
              <span className="agent-tool-primary-value" title={summary.primary.value}>
                {summary.primary.label === t('路径') && <FileIcon path={summary.primary.value} />}
                {summary.primary.label === t('目录') && <FolderIcon open />}
                <span className="agent-tool-primary-text">{summary.primary.value}</span>
              </span>
            </div>
          )}
          {summary.items.length > 0 && (
            <div className="agent-tool-chips">
              {summary.items.map((item) => (
                <span className="agent-tool-chip" key={`${item.label}:${item.value}`}>
                  <span className="agent-tool-chip-label">{item.label}</span>
                  <span className="agent-tool-chip-value" title={item.value}>
                    {item.value}
                  </span>
                </span>
              ))}
            </div>
          )}
        </div>
      ) : (
        <JsonBlock raw={raw} />
      )}
    </div>
  )
}

/** 结果：JSON 美化或纯文本；失败状态整块用错误色。 */
export function ToolResultView({ raw, failed }: { raw: string; failed: boolean }) {
  const parsed = useMemo(() => parseJsonObjectOrArray(raw), [raw])
  const copyText = useMemo(() => parsed?.pretty ?? raw, [parsed, raw])

  return (
    <div className="agent-tool-section">
      <SectionHead
        label={t('结果')}
        meta={`${failed ? t('失败 · ') : ''}${describeResult(raw)}`}
        actions={<CopyButton text={copyText} label={t('结果')} />}
      />
      {parsed ? (
        <JsonBlock raw={raw} />
      ) : (
        <pre className={`agent-tool-pre agent-tool-text ${failed ? 'is-error' : ''}`}>
          {plainTextNodes(raw)}
        </pre>
      )}
    </div>
  )
}

/** 结果体积摘要（给折叠状态下的卡片头用）。 */
export function resultHeadline(raw: string | undefined): string {
  if (!raw) return ''
  return formatBytes(raw.length)
}
