/**
 * JSON 树预览：可折叠节点，叶子节点显示值。
 *
 * 对应 dinotty 的 `StructuredPreview`（tree 视图），这里只做 JSON —— YAML/TOML
 * 需要额外解析器，当前后端也没有引入，故先按纯文本展示。
 */
import { useMemo, useState } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { t } from '../../i18n'
import { parseJsonTree, type JsonNode } from '../../files/preview'

function NodeRow({ node, depth }: { node: JsonNode; depth: number }) {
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
            <NodeRow key={`${child.key}-${i}`} node={child} depth={depth + 1} />
          ))}
        </div>
      )}
    </div>
  )
}

export function JsonPreview({ content }: { content: string }) {
  const parsed = useMemo(() => parseJsonTree(content), [content])

  if (parsed.error || !parsed.root) {
    return (
      <div className="json-preview">
        <div className="json-state error" role="alert">
          <strong>{t('JSON 解析失败')}</strong>
          <div className="json-state-desc">{parsed.error}</div>
        </div>
      </div>
    )
  }

  return (
    <div className="json-preview" role="tree" aria-label={t('JSON 结构')}>
      <NodeRow node={parsed.root} depth={0} />
    </div>
  )
}
