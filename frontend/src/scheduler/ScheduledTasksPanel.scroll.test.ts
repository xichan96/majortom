// @vitest-environment happy-dom
/**
 * 定时任务面板的滚动约束：面板外层固定高度，标题栏与错误条不滚动，
 * 只有 `.insp-content` 任务列表区滚动（overflow:auto）。
 */
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const css = readFileSync(resolve(__dirname, '../inspector/inspector.css'), 'utf8')

function rule(selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const m = css.match(new RegExp(`(^|\\n)${escaped}\\s*\\{([^}]*)\\}`))
  return m ? m[2] : ''
}

describe('定时任务面板滚动约束', () => {
  it('外层容器是固定高度的纵向 flex，内容区自己滚动', () => {
    const pane = rule('.insp-task-pane')
    expect(pane).toContain('display: flex')
    expect(pane).toContain('flex-direction: column')
    expect(pane).toContain('min-height: 0')

    const content = rule('.insp-task-pane > .insp-content')
    expect(content).toContain('overflow: auto')
    expect(content).toContain('min-height: 0')
  })

  it('标题栏与错误条不参与滚动（没有 overflow:auto）', () => {
    expect(rule('.insp-head')).not.toContain('overflow: auto')
    expect(rule('.insp-error')).not.toContain('overflow: auto')
  })
})
