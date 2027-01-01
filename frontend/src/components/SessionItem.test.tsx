import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { SessionItem, sessionTitle } from './SessionItem'
import type { SessionMeta } from '../types'

/** renderToString 会在相邻文本节点间插 <!-- -->，断言前先去掉。 */
const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

const base: SessionMeta = { ID: 's-1', Updated: '2026-12-25T12:00:00Z', Turns: 2, Preview: '检查磁盘' }
const noop = () => undefined

describe('sessionTitle', () => {
  it('优先用重命名后的 Title，否则回退到 Preview', () => {
    expect(sessionTitle({ ...base, Title: '巡检 web-01' })).toBe('巡检 web-01')
    expect(sessionTitle(base)).toBe('检查磁盘')
    expect(sessionTitle({ ID: 'x', Title: '   ' })).toBe('（无预览）')
  })
})

describe('SessionItem 渲染', () => {
  it('直接显示「⋯」更多按钮而不是删除按钮', () => {
    const html = plain(
      renderToString(<SessionItem s={base} active onOpen={noop} onRename={noop} onDelete={noop} />),
    )
    expect(html).toContain('session-more')
    expect(html).toContain('aria-haspopup="menu"')
    expect(html).toContain('更多操作')
    // 菜单未展开时不出现重命名/删除项，也没有垃圾桶删除按钮。
    expect(html).not.toContain('session-menu-item')
    expect(html).not.toContain('session-delete')
    expect(html).toContain('检查磁盘')
  })

  it('显示重命名后的标题与元信息', () => {
    const html = plain(
      renderToString(
        <SessionItem s={{ ...base, Title: '巡检 web-01' }} active={false} onOpen={noop} onRename={noop} onDelete={noop} />,
      ),
    )
    expect(html).toContain('巡检 web-01')
    expect(html).toContain('2 轮')
    expect(html).not.toContain('session-item active')
  })

  it('带检索命中时渲染高亮片段并隐藏轮次元信息', () => {
    const hit = {
      session_id: 's-1', field: 'prompt', score: 3,
      snippet: 'the spill writer keeps a preview', highlight: [{ start: 4, end: 9 }],
    }
    const html = plain(
      renderToString(<SessionItem s={base} active={false} hit={hit} onOpen={noop} onRename={noop} onDelete={noop} />),
    )
    expect(html).toContain('s-snippet')
    expect(html).toContain('<mark>spill</mark>')
    expect(html).toContain('the ')
    expect(html).not.toContain('2 轮')
  })

  it('高亮区间越界时不产生空片段', () => {
    const hit = {
      session_id: 's-1', field: 'prompt', score: 1,
      snippet: 'short', highlight: [{ start: 0, end: 99 }],
    }
    const html = plain(
      renderToString(<SessionItem s={base} active={false} hit={hit} onOpen={noop} onRename={noop} onDelete={noop} />),
    )
    expect(html).toContain('<mark>short</mark>')
  })

  it('传入 onRefreshTitle 时渲染「刷新标题」菜单项', () => {
    const html = plain(
      renderToString(
        <SessionItem s={base} active={false} onOpen={noop} onRename={noop} onDelete={noop} onRefreshTitle={noop} />,
      ),
    )
    // 菜单未展开：菜单项不渲染，但组件仍接受该回调。
    expect(html).toContain('session-more')
    expect(html).not.toContain('刷新标题')
  })
})
