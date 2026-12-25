import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { ApprovalModePopover, normalizeApprovalMode } from './Composer'

/** renderToString 会在相邻文本节点间插 <!-- -->，断言前先去掉。 */
const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

describe('审批模式弹层', () => {
  it('列出 manual / auto 两个选项', () => {
    const text = plain(renderToString(<ApprovalModePopover current="manual" onPick={() => undefined} />))
    expect(text).toContain('审批模式')
    expect(text).toContain('manual')
    expect(text).toContain('auto')
  })

  it('当前模式打勾', () => {
    const activeKey = (html: string, label: string) =>
      html.slice(html.indexOf('<span class="pop-key">'), html.indexOf(`<span class="pop-label">${label}</span>`))
    const auto = plain(renderToString(<ApprovalModePopover current="auto" onPick={() => undefined} />))
    expect(activeKey(auto, 'auto')).toContain('lucide-check')
    const manual = plain(renderToString(<ApprovalModePopover current="manual" onPick={() => undefined} />))
    expect(activeKey(manual, 'manual')).toContain('lucide-check')
  })

  it('空值 / 未知值按 manual 处理', () => {
    expect(normalizeApprovalMode('')).toBe('manual')
    expect(normalizeApprovalMode(undefined)).toBe('manual')
    expect(normalizeApprovalMode('weird')).toBe('manual')
    expect(normalizeApprovalMode('auto')).toBe('auto')
  })
})
