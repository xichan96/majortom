import { describe, expect, it } from 'vitest'
import { displayUserContent, parseSkillInvocation } from './skillPrompt'

const expanded = [
  "Follow the skill instructions below to complete the user's request.",
  '',
  '<skill name="git-commit">',
  '# Git Commit 助手',
  '',
  '根据 git diff 生成 commit message。',
  '</skill>',
  '',
  'Skill resource directory: /Users/x/.claude/skills/git-commit (if the skill instructions reference relative paths, read them with the skill_read tool)',
  '',
  'User request: 给这次改动写 commit message',
].join('\n')

describe('skillPrompt: 技能提示还原', () => {
  it('解析技能名与末尾请求', () => {
    expect(parseSkillInvocation(expanded)).toEqual({ name: 'git-commit', request: '给这次改动写 commit message' })
  })

  it('还原成 /技能名 任务', () => {
    expect(displayUserContent(expanded)).toBe('/git-commit 给这次改动写 commit message')
  })

  it('中文请求前缀与无请求', () => {
    const cn = '<skill name="ops-cli">\n正文\n</skill>\n\n用户请求：查 web-01'
    expect(displayUserContent(cn)).toBe('/ops-cli 查 web-01')
    expect(displayUserContent('<skill name="ops-cli">\n正文\n</skill>')).toBe('/ops-cli')
  })

  it('普通消息与畸形标记原样返回', () => {
    expect(displayUserContent('重新构建一下')).toBe('重新构建一下')
    expect(displayUserContent('提到 <skill name="x 但没有闭合引号')).toBe('提到 <skill name="x 但没有闭合引号')
    expect(parseSkillInvocation('no marker')).toBeNull()
  })

  it('正文里出现同名文字时不误判为请求', () => {
    const body = [
      '<skill name="doc">',
      '示例：User request: 这是正文里的示例',
      '</skill>',
      '',
      'User request: 真正的请求',
    ].join('\n')
    expect(displayUserContent(body)).toBe('/doc 真正的请求')
  })
})
