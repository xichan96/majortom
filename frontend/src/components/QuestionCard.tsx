import { useMemo, useState } from 'react'
import type { QuestionReq } from '../types'

export function QuestionCard({ question, onSubmit }: {
  question: QuestionReq
  onSubmit: (requestId: string, answers: Record<string, string>) => void
}) {
  const [selected, setSelected] = useState<Record<string, string[]>>({})
  const [other, setOther] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const toggle = (qid: string, label: string, multi: boolean) => {
    setError('')
    setSelected((prev) => {
      const cur = prev[qid] || []
      if (multi) return { ...prev, [qid]: cur.includes(label) ? cur.filter((x) => x !== label) : [...cur, label] }
      return { ...prev, [qid]: cur.includes(label) ? [] : [label] }
    })
  }
  const buildAnswer = (skip = false) => {
    const answers: Record<string, string> = {}
    for (const q of question.questions) {
      if (skip) { answers[q.id] = '用户跳过（未回答）'; continue }
      const parts = [...(selected[q.id] || [])]
      const extra = (other[q.id] || '').trim()
      if (extra) parts.push(extra)
      answers[q.id] = parts.join(', ')
    }
    return answers
  }
  const missing = useMemo(
    () => question.questions.filter((q) => !((selected[q.id] || []).length || (other[q.id] || '').trim())).length,
    [question.questions, selected, other],
  )
  const submit = () => {
    if (busy) return
    if (missing > 0) { setError(`还有 ${missing} 个问题没有回答`); return }
    setBusy(true); onSubmit(question.request_id, buildAnswer())
  }
  return (
    <div className="agent-question" role="form" aria-label="智能体需要你的回答">
      <div className="agent-question-head">
        <span className="agent-question-icon">?</span>
        <span>智能体需要你确认{question.questions.length > 1 ? `（${question.questions.length} 个问题）` : ''}</span>
      </div>
      {question.questions.map((q) => (
        <div className="q-item" key={q.id}>
          {q.header && <div className="q-header">{q.header}{q.multiSelect ? ' · 可多选' : ''}</div>}
          <div className="q-text">{q.question}</div>
          {q.options && q.options.length > 0 && (
            <div className="q-options">
              {q.options.map((o) => {
                const checked = (selected[q.id] || []).includes(o.label)
                return (
                  <label key={o.label} className={`q-option${checked ? ' selected' : ''}`}>
                    <input type={q.multiSelect ? 'checkbox' : 'radio'} name={q.id} checked={checked} onChange={() => toggle(q.id, o.label, Boolean(q.multiSelect))} />
                    <span>{o.label}{o.description && <small>{o.description}</small>}</span>
                  </label>
                )
              })}
            </div>
          )}
          <input className="q-input" type={q.isSecret ? 'password' : 'text'}
            placeholder={q.options && q.options.length ? '其他补充（可选）' : '输入你的回答…'}
            value={other[q.id] || ''} onChange={(e) => { setError(''); setOther((p) => ({ ...p, [q.id]: e.target.value })) }} />
        </div>
      ))}
      {error && <div className="notice error">{error}</div>}
      <div className="agent-question-actions">
        <button type="button" className="btn btn-sm btn-ghost" disabled={busy} onClick={() => { setBusy(true); onSubmit(question.request_id, {}) }}>拒绝回答</button>
        <button type="button" className="btn btn-sm btn-ghost" disabled={busy} onClick={() => { setBusy(true); onSubmit(question.request_id, buildAnswer(true)) }}>跳过</button>
        <button type="button" className="btn btn-sm btn-solid" disabled={busy} onClick={submit}>提交答案</button>
      </div>
    </div>
  )
}
