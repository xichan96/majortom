import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { CwdPopover, cwdLabel, parentDir } from './Composer'

/** renderToString 会在相邻文本节点间插 <!-- -->，断言前先去掉。 */
const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

describe('工作目录切换', () => {
  it('parentDir 返回上级目录，根目录仍返回根', () => {
    expect(parentDir('/Users/a/project')).toBe('/Users/a')
    expect(parentDir('/Users/a/project/')).toBe('/Users/a')
    expect(parentDir('/project')).toBe('/')
    expect(parentDir('/')).toBe('/')
    expect(parentDir('')).toBe('/')
  })

  it('cwdLabel 取目录名', () => {
    expect(cwdLabel('/Users/a/project')).toBe('project')
    expect(cwdLabel('/Users/a/project/')).toBe('project')
    expect(cwdLabel('/')).toBe('/')
    expect(cwdLabel('')).toBe('目录')
    expect(cwdLabel(undefined)).toBe('目录')
  })

  it('弹层展示当前目录、输入框与上级目录入口', () => {
    const html = plain(renderToString(<CwdPopover current="/Users/a/project" recents={['/tmp/other']} onPick={() => undefined} />))
    expect(html).toContain('工作目录')
    expect(html).toContain('/Users/a/project')
    expect(html).toContain('上级目录')
    expect(html).toContain('/tmp/other')
    expect(html).toContain('cwd-input')
    expect(html).toContain('切换')
  })

  it('当前目录是最上层时不再给出上级目录，且不重复列出当前目录', () => {
    const html = plain(renderToString(<CwdPopover current="/" recents={['/', '/tmp/other']} onPick={() => undefined} />))
    expect(html).not.toContain('上级目录')
    expect(html.split('/tmp/other').length - 1).toBe(1)
  })

  it('弹层提供逐级浏览目录的入口', () => {
    const html = plain(renderToString(<CwdPopover current="/Users/a/project" recents={[]} onPick={() => undefined} />))
    expect(html).toContain('浏览选择目录')
  })
})
