import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { ApprovalModeSwitch, normalizeApprovalMode } from './Composer'

/** renderToString 会在相邻文本节点间插 <!-- -->，断言前先去掉。 */
const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

describe('审批模式开关', () => {
  it('渲染成 role=switch 的开关并显示当前模式', () => {
    const manual = plain(renderToString(<ApprovalModeSwitch current="manual" onPick={() => undefined} />))
    expect(manual).toContain('role="switch"')
    expect(manual).toContain('aria-checked="false"')
    expect(manual).toContain('mode-chip')
    expect(manual).toContain('manual')
    const auto = plain(renderToString(<ApprovalModeSwitch current="auto" onPick={() => undefined} />))
    expect(auto).toContain('aria-checked="true"')
    expect(auto).toContain('auto')
    expect(auto).toContain('mode-chip auto')
  })

  it('空值 / 未知值按 manual 处理', () => {
    expect(normalizeApprovalMode('')).toBe('manual')
    expect(normalizeApprovalMode(undefined)).toBe('manual')
    expect(normalizeApprovalMode('weird')).toBe('manual')
    expect(normalizeApprovalMode('auto')).toBe('auto')
  })
})
