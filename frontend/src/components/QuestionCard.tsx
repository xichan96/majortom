/**
 * 交互式提问卡 —— `question_request` 的渲染与提交（移植自 dojo `QuestionCard.tsx`，
 * 适配 majortom 的协议：`answers` 是「题目 id → 单字符串」）。
 *
 * 与审批卡的区别：审批是「允许/拒绝」，提问是**补充信息**。
 *
 * 提交后不做乐观删除：服务端在手动模式下阻塞在这个工具调用上，直到收到
 * `question_response`；失败（会话忙/中断）时卡片还在，用户可以直接重试。
 * 这里只在本地短暂禁用，防止连点产生两次回答。
 */
import { useMemo, useState } from 'react'
import { HelpCircle, Send } from 'lucide-react'
import { t } from '../i18n'
import type { QuestionReq } from '../types'

/** 提交后本地禁用的时长：足够帧往返，又不会在失败时把用户永远卡住。 */
const SUBMIT_LOCK_MS = 4000

/** 自由输入的答案前缀（与 dojo/Codex 的 `user_note:` 约定一致）。 */
const USER_NOTE_PREFIX = 'user_note: '

interface QuestionCardProps {
  question: QuestionReq
  /** 提交答案；`declined = true` 表示用户明确拒绝回答（此时 `answers` 为空） */
  onSubmit: (requestId: string, answers: Record<string, string>, declined?: boolean) => void
  /** 外部禁用的场景（例如会话正在切换） */
  disabled?: boolean
}

interface Draft {
  selected: string[]
  other: string
}

export function QuestionCard({ question, onSubmit, disabled = false }: QuestionCardProps) {
  const [drafts, setDrafts] = useState<Record<string, Draft>>({})
  const [error, setError] = useState<string | null>(null)
  const [locked, setLocked] = useState(false)

  const total = question.questions.length
  const busy = disabled || locked

  const draftOf = (id: string): Draft => drafts[id] ?? { selected: [], other: '' }

  const update = (id: string, next: Draft) => {
    setDrafts((prev) => ({ ...prev, [id]: next }))
    setError(null)
  }

  const toggle = (id: string, label: string, multi: boolean) => {
    const draft = draftOf(id)
    if (multi) {
      const selected = draft.selected.includes(label)
        ? draft.selected.filter((v) => v !== label)
        : [...draft.selected, label]
      update(id, { ...draft, selected })
    } else {
      update(id, { ...draft, selected: draft.selected.includes(label) ? [] : [label] })
    }
  }

  const missing = useMemo(() => {
    let count = 0
    for (const q of question.questions) {
      const draft = drafts[q.id]
      const has = (draft?.selected.length ?? 0) > 0 || (draft?.other.trim() ?? '') !== ''
      if (!has) count++
    }
    return count
  }, [question.questions, drafts])

  const lock = () => {
    setLocked(true)
    window.setTimeout(() => setLocked(false), SUBMIT_LOCK_MS)
  }

  const handleSubmit = () => {
    if (busy) return
    if (missing > 0) {
      setError(t('还有 {n} 个问题没有回答', { n: missing }))
      return
    }
    const answers: Record<string, string> = {}
    for (const q of question.questions) {
      const draft = draftOf(q.id)
      const parts = [...draft.selected]
      const note = draft.other.trim()
      if (note !== '') parts.push(USER_NOTE_PREFIX + note)
      answers[q.id] = parts.join(', ')
    }
    setError(null)
    lock()
    onSubmit(question.request_id, answers)
  }

  // 跳过：每个问题填一个明确的“未回答”标记，避免把空串当成答案。
  const handleSkip = () => {
    if (busy) return
    const answers: Record<string, string> = {}
    for (const q of question.questions) answers[q.id] = t('用户跳过（未回答）')
    setError(null)
    lock()
    onSubmit(question.request_id, answers)
  }

  // 拒绝回答：显式告知模型「用户不想答」，而不是一直等或伪装成一次空回答。
  const handleDecline = () => {
    if (busy) return
    setError(null)
    lock()
    onSubmit(question.request_id, {}, true)
  }

  return (
    <div className="agent-question" role="form" aria-label={t('智能体需要你的回答')}>
      <div className="agent-question-head">
        <HelpCircle className="agent-question-icon" />
        <span className="agent-question-title">
          {t('智能体需要你确认')}{total > 1 ? t('（{n} 个问题）', { n: total }) : ''}
        </span>
      </div>

      {/* 题目可能很多：滚动区只包住题目，标题和操作栏常驻，提交按钮不会被挤出去。 */}
      <div className="agent-question-body">
        {question.questions.map((q) => {
          const draft = draftOf(q.id)
          const inputId = `q-${question.request_id}-${q.id}`
          return (
            <div className="agent-question-item" key={q.id}>
              <div className="agent-question-item-head">
                {q.header && <span className="tag tag-amber agent-question-header">{q.header}</span>}
                <span className="agent-question-text">{q.question}</span>
              </div>

              {q.options && q.options.length > 0 && (
                <div className="agent-question-options" role="group" aria-label={q.header}>
                  {q.options.map((option) => {
                    const checked = draft.selected.includes(option.label)
                    const multi = q.multiSelect === true
                    return (
                      <button
                        type="button"
                        key={option.label}
                        className={`agent-question-option ${checked ? 'is-selected' : ''}`}
                        aria-pressed={checked}
                        disabled={busy}
                        onClick={() => toggle(q.id, option.label, multi)}
                      >
                        <span className={`agent-question-check ${multi ? 'is-multi' : ''}`} aria-hidden="true" />
                        <span className="agent-question-option-body">
                          <span className="agent-question-option-label">{option.label}</span>
                          {option.description && (
                            <span className="agent-question-option-desc">{option.description}</span>
                          )}
                          {checked && option.preview && (
                            <pre className="agent-question-option-preview">{option.preview}</pre>
                          )}
                        </span>
                      </button>
                    )
                  })}
                </div>
              )}

              <label className="agent-question-other" htmlFor={inputId}>
                <span>{q.options && q.options.length > 0 ? t('其他（自由输入）') : t('你的回答')}</span>
                <input
                  id={inputId}
                  type={q.isSecret ? 'password' : 'text'}
                  autoComplete="off"
                  value={draft.other}
                  disabled={busy}
                  placeholder={q.isSecret ? t('内容会被掩码显示') : t('直接输入，或选择上面的选项')}
                  onChange={(event) => update(q.id, { ...draft, other: event.target.value })}
                />
              </label>
            </div>
          )
        })}
      </div>

      {error && <p className="agent-question-error">{error}</p>}

      <div className="agent-question-actions">
        <button type="button" className="btn btn-sm btn-ghost" disabled={busy} onClick={handleSkip}>
          {t('跳过')}
        </button>
        <button
          type="button"
          className="btn btn-sm btn-ghost agent-question-decline"
          disabled={busy}
          onClick={handleDecline}
          title={t('告诉模型你不想回答这个问题')}
        >
          {t('拒绝回答')}
        </button>
        <button type="button" className="btn btn-sm btn-solid" disabled={busy} onClick={handleSubmit}>
          <Send />
          {locked ? t('已提交，等待继续…') : t('提交回答')}
        </button>
      </div>
    </div>
  )
}
