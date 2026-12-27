import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { ToolGroup } from './ToolGroup'
import { CopyMessageButton } from './CopyMessageButton'
import { QuestionCard } from './QuestionCard'
import type { ToolItem } from '../types'
import { UsageBadge } from './UsageBadge'
import { formatCost, formatTokens } from '../usageFormat'
import { splitDataUrl } from '../imageInput'

const tool = (over: Partial<ToolItem> & Pick<ToolItem, 'id' | 'name' | 'status'>): ToolItem => ({
  kind: 'tool',
  ...over,
})

/** renderToString 会在相邻文本节点间插 <!-- -->，断言前先去掉。 */
const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

describe('ToolGroup 渲染冒烟', () => {
  it('完成的连续调用收成一行工作轨迹，不带步骤详情', () => {
    const html = renderToString(
      <ToolGroup
        tools={[
          tool({ id: 't1', name: 'Grep', status: 'completed', args: '{"pattern":"foo","path":"internal"}' }),
          tool({ id: 't2', name: 'Grep', status: 'completed', args: '{"pattern":"bar","path":"internal"}' }),
          tool({ id: 't3', name: 'Read', status: 'completed', args: '{"file_path":"a/b.go"}', content: 'line1\nline2' }),
        ]}
      />,
    )
    const text = plain(html)
    expect(text).toContain('工作轨迹')
    expect(text).toContain('3 步')
    expect(text).toContain('Grep ×2')
    expect(text).toContain('Read ×1')
    expect(text).not.toContain('line1')
  })

  it('运行中展开当前步骤并展示参数与结果骨架', () => {
    const html = renderToString(
      <ToolGroup
        tools={[
          tool({ id: 't1', name: 'Grep', status: 'completed', args: '{"pattern":"foo"}' }),
          tool({ id: 't2', name: 'Bash', status: 'running', args: '{"command":"go test ./..."}', startedAt: 1000 }),
        ]}
      />,
    )
    const text = plain(html)
    // 工作中不显示「工作轨迹」字样，只报当前状态
    expect(text).not.toContain('工作轨迹')
    expect(text).toContain('正在 Bash · go test ./...')
    expect(text).toContain('已完成 1 步')
    expect(text).toContain('执行中')
    expect(text).toContain('go test ./...')
    expect(html).toContain('agent-tools-skeleton')
    // 执行中轨迹区限高滚动，且只展开当前步骤：已完成的 Grep 只保留单行，不渲染详情
    expect(html).toContain('agent-tools-body is-live')
    expect(html.split('agent-tools-detail').length - 1).toBe(1)
    expect(text).toContain('foo')
  })

  it('轮次仍在进行（live）时即使暂时没有 running 步骤也保持展开', () => {
    const html = renderToString(
      <ToolGroup
        live
        tools={[
          tool({ id: 't1', name: 'Grep', status: 'completed', args: '{"pattern":"foo"}' }),
          tool({ id: 't2', name: 'Read', status: 'completed', args: '{"file_path":"a/b.go"}', content: 'line1' }),
        ]}
      />,
    )
    const text = plain(html)
    // 没有 running 步骤 = 工具间隙，头部报「模型思考中…」
    expect(text).not.toContain('工作轨迹')
    expect(text).toContain('模型思考中…')
    expect(text).toContain('已完成 2 步')
    expect(html).toContain('agent-tools-body is-live')
    expect(html).toContain('aria-expanded="true"')
    // 只有最新一步保持展开，前面的步骤仍是单行
    expect(html.split('agent-tools-detail').length - 1).toBe(1)
    expect(text).toContain('line1')
  })

  it('轮次结束后（live=false）整组折叠成一行', () => {
    const html = renderToString(
      <ToolGroup
        tools={[
          tool({ id: 't1', name: 'Grep', status: 'completed', args: '{"pattern":"foo"}' }),
          tool({ id: 't2', name: 'Read', status: 'completed', args: '{"file_path":"a/b.go"}', content: 'line1' }),
        ]}
      />,
    )
    const text = plain(html)
    expect(text).toContain('2 步')
    expect(text).not.toContain('执行中')
    expect(text).not.toContain('模型思考中')
    expect(html).not.toContain('agent-tools-body')
    expect(text).not.toContain('line1')
  })

  it('失败时自动展开错误结果', () => {
    const html = renderToString(
      <ToolGroup tools={[tool({ id: 't1', name: 'Bash', status: 'failed', args: '{"command":"ls"}', content: 'boom' })]} />,
    )
    expect(html).toContain('is-failed')
    expect(html).toContain('boom')
  })

  it('单个工具渲染成紧凑单行，不带工作轨迹标题', () => {
    const html = renderToString(
      <ToolGroup
        tools={[tool({ id: 't1', name: 'Read', status: 'completed', args: '{"file_path":"internal/app/x.go"}', content: 'line1' })]}
      />,
    )
    expect(html).toContain('internal/app/x.go')
    expect(html).toContain('file-icon-go')
    expect(html).not.toContain('工作轨迹')
    expect(html).not.toContain('line1')
  })
})

describe('QuestionCard 渲染冒烟', () => {
  it('渲染选项与输入框', () => {
    const html = renderToString(
      <QuestionCard
        question={{
          request_id: 'req_1',
          questions: [
            {
              id: 'scope',
              header: '范围',
              question: '清理哪些数据？',
              options: [{ label: '全部', description: '重置所有' }],
              multiSelect: true,
            },
          ],
        }}
        onSubmit={() => undefined}
      />,
    )
    expect(html).toContain('清理哪些数据？')
    expect(html).toContain('全部')
    expect(html).toContain('提交回答')
    expect(html).toContain('跳过')
    expect(html).toContain('拒绝回答')
  })
})

describe('CopyMessageButton 渲染冒烟', () => {
  it('渲染带无障碍标签的复制按钮', () => {
    const html = plain(renderToString(<CopyMessageButton text="hello" />))
    expect(html).toContain('msg-copy')
    expect(html).toContain('复制')
    expect(html).toContain('aria-label')
  })
})

describe('UsageBadge 与格式化', () => {
  it('没有用量就不显示', () => {
    expect(renderToString(<UsageBadge usage={null} />)).toBe('')
    expect(renderToString(<UsageBadge usage={{ tokens: 0 }} />)).toBe('')
  })

  it('展示 token 与成本', () => {
    const html = renderToString(<UsageBadge usage={{ tokens: 12345, costUsd: 0.0123 }} />)
    expect(html).toContain('12.3k')
    expect(html).toContain('tokens')
    expect(html).toContain('$0.0123')
  })

  it('格式化边界', () => {
    expect(formatTokens(999)).toBe('999')
    expect(formatTokens(1500)).toBe('1.5k')
    expect(formatTokens(2_500_000)).toBe('2.50M')
    expect(formatCost(0)).toBeNull()
    expect(formatCost(null)).toBeNull()
    expect(formatCost(1.5, 'CNY')).toBe('¥1.5000')
  })
})

describe('imageInput.splitDataUrl', () => {
  it('拆分 mime 与 base64', () => {
    expect(splitDataUrl('data:image/jpeg;base64,AAAA', 'image/png')).toEqual({
      mime_type: 'image/jpeg',
      data: 'AAAA',
    })
  })

  it('没有前缀时用兜底 mime', () => {
    expect(splitDataUrl('AAAA', 'image/png')).toEqual({ mime_type: 'image/png', data: 'AAAA' })
  })
})
