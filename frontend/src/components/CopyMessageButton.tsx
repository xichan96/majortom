/**
 * 对话气泡的悬浮复制按钮：鼠标移入消息行时在气泡下方出现图标按钮（不带文字，
 * 悬浮/读屏靠 aria-label 说明）。复制的是消息原文（Markdown 源码，而不是渲染后的文本）。
 */
import { useEffect, useRef, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { t } from '../i18n'

const COPIED_MS = 1200

export function CopyMessageButton({ text }: { text: string }) {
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
      timer.current = window.setTimeout(() => setCopied(false), COPIED_MS)
    } catch {
      // 剪贴板不可用（非安全上下文 / 权限被拒）：保持无反馈，不打断阅读。
    }
  }

  return (
    <button
      type="button"
      className={`msg-copy${copied ? ' is-copied' : ''}`}
      aria-label={copied ? t('已复制') : t('复制这条消息')}
      title={copied ? t('已复制') : t('复制这条消息')}
      onClick={() => void copy()}
    >
      {copied ? <Check /> : <Copy />}
    </button>
  )
}
