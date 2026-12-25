import { useState } from 'react'
import { TriangleAlert } from 'lucide-react'
import type { ApprovalReq } from '../types'

export function ApprovalCard({ approval, onRespond }: {
  approval: ApprovalReq
  onRespond: (requestId: string, allowed: boolean, scope: 'once' | 'session' | 'always') => void
}) {
  const [busy, setBusy] = useState(false)
  const respond = (allowed: boolean, scope: 'once' | 'session' | 'always') => {
    if (busy) return
    setBusy(true)
    onRespond(approval.request_id, allowed, scope)
  }
  return (
    <div className="agent-approval" role="alertdialog" aria-label="工具调用需要审批">
      <div className="agent-approval-head">
        <span className="agent-approval-icon"><TriangleAlert /></span>
        <span className="agent-approval-title">需要你确认：<code>{approval.title || '操作'}</code></span>
      </div>
      <p className="agent-approval-note">
        智能体想执行这个操作，需要你授权后才会继续。<strong>不批准就不会执行</strong>。
        {approval.device && <> 设备：<code>{approval.device}</code></>}
        {approval.default_deny && <> 该操作默认拒绝，请确认后再允许。</>}
      </p>
      {approval.detail && <pre className="agent-approval-args">{approval.detail}</pre>}
      <div className="agent-approval-actions">
        <button type="button" className="btn btn-sm btn-solid" disabled={busy} onClick={() => respond(true, 'once')}>允许一次</button>
        {approval.allow_remember && (
          <>
            <button type="button" className="btn btn-sm" disabled={busy} onClick={() => respond(true, 'session')}>本次会话允许</button>
            <button type="button" className="btn btn-sm" disabled={busy} onClick={() => respond(true, 'always')}>始终允许</button>
          </>
        )}
        <button type="button" className="btn btn-sm btn-ghost" disabled={busy} onClick={() => respond(false, 'once')}>拒绝</button>
      </div>
    </div>
  )
}
