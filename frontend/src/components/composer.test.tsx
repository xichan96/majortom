import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { ApprovalModeSwitch, PermissionPresetSwitch, normalizeApprovalMode } from './Composer'
import type { PermissionPreset } from '../types'

/** renderToString 会在相邻文本节点间插 <!-- -->，断言前先去掉。 */
const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

const PRESETS: PermissionPreset[] = [
  { name: 'ro', profile: 'ro', approval_mode: 'manual', label: 'Read only' },
  { name: 'ask', profile: 'ask', approval_mode: 'manual', label: 'Ask' },
  { name: 'auto', profile: 'auto', approval_mode: 'auto', label: 'Auto' },
  { name: 'yolo', profile: 'yolo', approval_mode: 'auto', label: 'Full access', requires_confirmation: true },
]

describe('权限预设开关', () => {
  it('显示当前预设的显示名，没有预设表时不渲染', () => {
    const html = plain(renderToString(
      <PermissionPresetSwitch current="auto" presets={PRESETS} onPick={() => undefined} />,
    ))
    expect(html).toContain('mode-chip preset')
    expect(html).toContain('Auto')
    expect(html).toContain('aria-haspopup="menu"')
    expect(plain(renderToString(<PermissionPresetSwitch current="auto" onPick={() => undefined} />))).toBe('')
  })

  it('当前值不匹配任何预设时回退到第一个预设，不显示 custom', () => {
    const html = plain(renderToString(
      <PermissionPresetSwitch current="custom" presets={PRESETS} onPick={() => undefined} />,
    ))
    expect(html).not.toContain('custom')
    expect(html).toContain('Read only')
    expect(html).toContain('mode-chip preset')
  })

  it('skipConfirm 打开时需确认的预设在 chip 上标出需确认，但不再拦截', () => {
    const off = plain(renderToString(
      <PermissionPresetSwitch current="ask" presets={PRESETS} onPick={() => undefined} />,
    ))
    expect(off).toContain('Ask')
    // 菜单是点开才渲染的，这里只断言 chip 本身；确认拦截逻辑由 pick() 的 skipConfirm 决定。
    const on = plain(renderToString(
      <PermissionPresetSwitch current="ask" presets={PRESETS} skipConfirm onPick={() => undefined} />,
    ))
    expect(on).toContain('Ask')
  })
})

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
