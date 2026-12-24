import { useEffect, useState } from 'react'
import type { ToolStatus } from '../types'

const STATE: Record<ToolStatus, { label: string; cls: string }> = {
  running: { label: '执行中', cls: 'running' },
  completed: { label: '完成', cls: 'completed' },
  failed: { label: '失败', cls: 'failed' },
}

export function ToolCard({ name, summary, content, status }: { name: string; summary?: string; content?: string; status: ToolStatus }) {
  const [open, setOpen] = useState(status === 'running')
  useEffect(() => { if (status === 'running') setOpen(true) }, [status])
  const meta = STATE[status]
  const hasDetail = Boolean(summary || content)
  return (
    <div className="agent-tool">
      <button type="button" className="agent-tool-head" onClick={() => hasDetail && setOpen((v) => !v)}>
        <span className="agent-tool-icon">⌘</span>
        <span className="agent-tool-name">{name || 'tool'}</span>
        <span className={`agent-tool-state ${meta.cls}`}><i className="dot" />{meta.label}</span>
        <span className="agent-tool-meta" title={summary}>{summary || ''}</span>
        {hasDetail && <span className="agent-tool-chevron">{open ? '▾' : '▸'}</span>}
      </button>
      {open && hasDetail && (
        <div className="agent-tool-body">
          {summary && <pre className="agent-tool-detail">{summary}</pre>}
          {content !== undefined && content !== '' && (
            <pre className={`agent-tool-detail${status === 'failed' ? ' failed' : ''}`}>{content}</pre>
          )}
        </div>
      )}
    </div>
  )
}
