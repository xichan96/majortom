import { afterEach, describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { DEFAULT_LANG, EN, LANG_OPTIONS, getLang, normalizeLang, setLang, t } from './i18n'
import { ApprovalCard } from './components/ApprovalCard'
import { UsageBadge } from './components/UsageBadge'
import { summarizeToolArgs, describeResult } from './toolFormat'

afterEach(() => {
  // 语言是模块级状态：每个用例后复位，避免互相影响。
  setLang(DEFAULT_LANG)
})

describe('i18n 语言状态', () => {
  it('默认中文', () => {
    expect(getLang()).toBe('zh')
    expect(t('设置')).toBe('设置')
  })

  it('切换英文后取英文词条', () => {
    setLang('en')
    expect(getLang()).toBe('en')
    expect(t('设置')).toBe('Settings')
    expect(t('已发现角色 · {n}', { n: 3 })).toBe('Discovered roles · 3')
  })

  it('未收录的词条回落到中文原文', () => {
    setLang('en')
    expect(t('这条文案还没有英文翻译')).toBe('这条文案还没有英文翻译')
  })

  it('归一化：空值 / 未知值回落到默认语言', () => {
    expect(normalizeLang('EN ')).toBe('en')
    expect(normalizeLang('fr')).toBe('zh')
    expect(normalizeLang('')).toBe('zh')
    expect(normalizeLang(undefined)).toBe('zh')
    expect(normalizeLang(null)).toBe('zh')
  })

  it('设置界面提供中文与英文两个选项', () => {
    expect(LANG_OPTIONS.map((o) => o.value)).toEqual(['zh', 'en'])
  })

  it('EN 词条表没有空值', () => {
    const empty = Object.entries(EN).filter(([, v]) => !v.trim())
    expect(empty).toEqual([])
  })
})

describe('i18n 渲染联动', () => {
  it('审批卡随语言切换', () => {
    const approval = {
      request_id: 'r1', title: 'Bash', detail: 'ls', allow_remember: true,
    } as Parameters<typeof ApprovalCard>[0]['approval']
    const zh = renderToString(<ApprovalCard approval={approval} onRespond={() => undefined} />)
    expect(zh).toContain('允许一次')

    setLang('en')
    const en = renderToString(<ApprovalCard approval={approval} onRespond={() => undefined} />)
    expect(en).toContain('Allow once')
    expect(en).toContain('Always allow')
  })

  it('用量徽标的悬浮提示随语言切换', () => {
    const usage = { tokens: 1500, promptTokens: 1000, completionTokens: 500 }
    expect(renderToString(<UsageBadge usage={usage} />)).toContain('Token 用量：')
    setLang('en')
    expect(renderToString(<UsageBadge usage={usage} />)).toContain('Token usage:')
  })

  it('工具参数摘要随语言切换', () => {
    const raw = '{"file_path":"a.go"}'
    expect(summarizeToolArgs('Read', raw)?.primary?.label).toBe('路径')
    setLang('en')
    expect(summarizeToolArgs('Read', raw)?.primary?.label).toBe('Path')
    expect(describeResult('{"a":1}')).toBe('JSON · 1 fields')
  })
})
