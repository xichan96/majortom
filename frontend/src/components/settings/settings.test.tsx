import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import type { SettingsPayload, SettingsSnapshot } from '../../types'
import { cloneSettings, editablePatch } from './SettingsModal'
import { GeneralSection, LANG_OPTIONS, LlmSection, roleFilePreview, skillDir, tomlPreview } from './sections'
import { KvTable, ModelsTable, PermissionPresetsTable, Seg, Switch } from './controls'

const settings = (over: Partial<SettingsPayload> = {}): SettingsPayload => ({
  provider: 'openai', base_url: 'https://api.openai.com/v1',
  api_key_set: true, api_key_mask: 'sk-a…(51 chars)', api_key_env_fallback: false,
  model: 'gpt-4o-mini', reasoning_effort: 'high', show_thinking: true,
  context_window: 0, max_tokens: 0, reserve_tokens: 16384, max_steps: 0,
  memory_window: 100, compress_threshold: 0, auto_compact: true, compact_ratio: 0.75,
  models: [], model_aliases: {}, approval_mode: 'manual', permission_profile: '',
  role_permissions: {}, workspace_permissions: {}, mcp_servers: [], hooks: [],
  audit_enabled: true, telemetry_enabled: true, language: 'zh',
  ...over,
})

const snapshot = (s: SettingsPayload = settings()): SettingsSnapshot => ({
  settings: s,
  config_path: '/tmp/config.toml',
  home: '/tmp/home',
  data_dir: '/tmp/data',
  workspace: '/tmp/workspace',
  version: 'dev',
  roles: [
    { name: 'ops', description: '运维', model: 'gpt-4o-mini', skills: ['disk'], allow_tools: ['Read'], deny_tools: [], prompt: '你是运维。', path: '/tmp/home/roles/ops.md', builtin: false, active: true, editable: true },
    { name: 'dev', description: '开发', builtin: false, active: false, editable: false, path: '/proj/.majortom/roles/dev.md' },
  ],
  skills: [{ name: 'disk-check', description: '磁盘排查', path: '/tmp/home/skills/disk-check/SKILL.md' }],
  rules: {
    trusted: false, project_root: '/proj', global_path: '/tmp/home/AGENTS.md', global_content: '# 全局规则\n',
    project_path: '/proj/.mjt/AGENTS.md', project_content: '', untrusted: ['.mjt/AGENTS.md'],
  },
})

const plain = (html: string) => html.replace(/<!--.*?-->/g, '')

describe('设置草稿差异（editablePatch）', () => {
  it('未修改时返回空补丁，不发送任何字段', () => {
    const base = settings()
    expect(editablePatch(cloneSettings(base), base)).toEqual({})
  })

  it('只发送改动的字段', () => {
    const base = settings()
    const draft = cloneSettings(base)
    draft.model = 'claude-sonnet-4'
    draft.auto_compact = false
    const patch = editablePatch(draft, base)
    expect(Object.keys(patch).sort()).toEqual(['auto_compact', 'model'])
    expect(patch.model).toBe('claude-sonnet-4')
    expect(patch.auto_compact).toBe(false)
  })

  it('空 api_key 不进入补丁；填了才发送', () => {
    const base = settings()
    const draft = cloneSettings(base)
    draft.api_key = '   '
    expect(editablePatch(draft, base)).toEqual({})
    draft.api_key = ' sk-new '
    expect(editablePatch(draft, base).api_key).toBe('sk-new')
  })

  it('深拷贝后的草稿修改不影响已保存基线', () => {
    const base = settings({ models: [{ provider: 'openai', model: 'a' }], role_permissions: { ops: 'ask' } })
    const draft = cloneSettings(base)
    draft.models[0].model = 'b'
    draft.role_permissions.ops = 'full'
    expect(base.models[0].model).toBe('a')
    expect(base.role_permissions.ops).toBe('ask')
  })

  it('切换思考模式会把 reasoning_effort=off 放进补丁', () => {
    const base = settings({ reasoning_effort: 'high' })
    const draft = cloneSettings(base)
    draft.reasoning_effort = 'off'
    expect(editablePatch(draft, base)).toEqual({ reasoning_effort: 'off' })
  })

  it('show_thinking 改动进入补丁，默认不改动时不发', () => {
    const base = settings()
    expect(editablePatch(cloneSettings(base), base)).toEqual({})
    const draft = cloneSettings(base)
    draft.show_thinking = false
    expect(editablePatch(draft, base)).toEqual({ show_thinking: false })
  })

  it('切换界面语言会把 language 放进补丁', () => {
    const base = settings()
    const draft = cloneSettings(base)
    draft.language = 'en'
    expect(editablePatch(draft, base)).toEqual({ language: 'en' })
  })

  it('权限预设相关字段改动会进补丁', () => {
    const base = settings({ permission_presets: [{ name: 'ask', profile: 'ask', approval_mode: 'manual' }] })
    const draft = cloneSettings(base)
    draft.permission_presets = [{ name: 'review', profile: 'readonly', approval_mode: 'manual' }]
    draft.default_permission_preset = 'review'
    draft.permission_skip_confirmations = true
    const patch = editablePatch(draft, base)
    expect(Object.keys(patch).sort()).toEqual([
      'default_permission_preset', 'permission_presets', 'permission_skip_confirmations',
    ])
  })
})

describe('通用分区（界面语言）', () => {
  it('默认提供中文与英文两个选项', () => {
    expect(LANG_OPTIONS.map((o) => o.value)).toEqual(['zh', 'en'])
  })

  it('当前语言高亮，未配置时回落到中文', () => {
    const renderGeneral = (language: string) => {
      const s = settings({ language })
      return plain(renderToString(
        <GeneralSection ctx={{
          draft: s, snapshot: snapshot(s),
          set: () => undefined, onCommand: () => undefined, toast: () => undefined,
          onSnapshot: () => undefined, reload: async () => undefined,
        }} />,
      ))
    }
    expect(renderGeneral('en')).toContain('class="on">English<')
    expect(renderGeneral('')).toContain('class="on">中文<')
  })
})

describe('设置分区渲染冒烟', () => {
  it('Seg 当前项高亮，点击回调传入值', () => {
    const html = plain(renderToString(<Seg value="manual" options={[{ value: 'manual', label: 'manual' }, { value: 'auto', label: 'auto' }]} onChange={() => undefined} />))
    expect(html).toContain('class="on"')
    expect(html).toContain('manual')
    expect(html).toContain('auto')
  })

  it('Switch 通过 aria-checked 暴露开/关', () => {
    const on = renderToString(<Switch on onChange={() => undefined} label="审计日志" />)
    expect(on).toContain('aria-checked="true"')
    expect(on).toContain('switch on')
    const off = renderToString(<Switch on={false} onChange={() => undefined} label="审计日志" />)
    expect(off).toContain('aria-checked="false"')
  })

  it('思考模式开关：关闭时隐藏档位，开启时展示档位', () => {
    const renderLlm = (effort: string) => {
      const s = settings({ reasoning_effort: effort })
      return plain(renderToString(
        <LlmSection ctx={{
          draft: s, snapshot: snapshot(s),
          set: () => undefined, onCommand: () => undefined, toast: () => undefined,
          onSnapshot: () => undefined, reload: async () => undefined,
        }} />,
      ))
    }
    const off = renderLlm('off')
    expect(off).toContain('思考模式')
    expect(off).toContain('aria-checked="false"')
    expect(off).toContain('思考 关闭')
    expect(off).not.toContain('推理强度档位')

    const on = renderLlm('high')
    expect(on).toContain('aria-checked="true"')
    expect(on).toContain('推理强度档位')
    expect(on).toContain('xhigh')
  })

  it('自定义模型表渲染行与空态', () => {
    const empty = plain(renderToString(<ModelsTable models={[]} onChange={() => undefined} />))
    expect(empty).toContain('还没有自定义模型')
    const html = plain(renderToString(
      <ModelsTable
        models={[{ provider: 'openai', model: 'gpt-4o-mini', context_window: 128000, max_output: 16384, reasoning: true, input_price: 0.15, output_price: 0.6 }]}
        onChange={() => undefined}
      />,
    ))
    expect(html).toContain('gpt-4o-mini')
    expect(html).toContain('128000')
    expect(html).toContain('checked')
    expect(html).toContain('添加模型')
    expect(html).toContain('lucide-plus')
  })

  it('键值表显示已有行与删除按钮', () => {
    const html = plain(renderToString(
      <KvTable rows={{ fast: 'openai/gpt-4o-mini' }} onChange={() => undefined} keyLabel="别名" valueLabel="指向" keyPlaceholder="alias" addLabel="添加别名" />,
    ))
    expect(html).toContain('fast')
    expect(html).toContain('openai/gpt-4o-mini')
    expect(html).toContain('删除')
    expect(html).toContain('添加别名')
  })

  it('权限预设表渲染生效预设行与添加按钮', () => {
    const html = plain(renderToString(
      <PermissionPresetsTable
        presets={[
          { name: 'ask', profile: 'ask', approval_mode: 'manual', label: 'Ask' },
          { name: 'review', profile: 'readonly', approval_mode: 'manual', label: 'Review', requires_confirmation: true },
        ]}
        onChange={() => undefined}
      />,
    ))
    expect(html).toContain('review')
    expect(html).toContain('Review')
    expect(html).toContain('readonly')
    expect(html).toContain('checked')
    expect(html).toContain('添加预设')
    const empty = plain(renderToString(<PermissionPresetsTable presets={[]} onChange={() => undefined} />))
    expect(empty).toContain('还没有权限预设')
  })
})

describe('源文件预览', () => {
  it('角色预览输出 frontmatter 与正文', () => {
    const text = roleFilePreview({
      name: 'ops', description: '运维\n值班', model: 'gpt-4o-mini', principle: '先止血再定位',
      skills: ['disk-check', 'helm-ops'],
      allow_tools: ['Read', 'Grep'], deny_tools: ['Write'], prompt: '你是运维值班。',
    })
    expect(text).toContain('---\nname: ops\n')
    expect(text).toContain('description: 运维 值班\n')
    expect(text).toContain('principle: 先止血再定位\n')
    expect(text).toContain('skills: disk-check, helm-ops')
    expect(text).toContain('allow_tools: Read, Grep')
    expect(text).toContain('deny_tools: Write')
    expect(text.endsWith('你是运维值班。')).toBe(true)
  })

  it('角色预览省略空字段', () => {
    const text = roleFilePreview({ name: 'min', description: '', model: '', principle: '', skills: [], allow_tools: [], deny_tools: [], prompt: '只做一件事。' })
    expect(text).toBe('---\nname: min\n---\n\n只做一件事。')
  })

  it('config.toml 预览包含草稿的核心键', () => {
    const text = tomlPreview(settings({ model: 'm2', auto_compact: false, compact_ratio: 0.6, model_aliases: { fast: 'openai/gpt-4o-mini' } }))
    expect(text).toContain('model = "m2"')
    expect(text).toContain('auto_compact = false')
    expect(text).toContain('compact_ratio = 0.6')
    expect(text).toContain('[model_aliases]')
    expect(text).toContain('fast = "openai/gpt-4o-mini"')
    expect(text).not.toContain('sk-')
  })

  it('config.toml 预览输出权限预设与默认预设', () => {
    const text = tomlPreview(settings({
      default_permission_preset: 'review',
      permission_skip_confirmations: true,
      permission_presets: [{ name: 'review', profile: 'readonly', approval_mode: 'manual', label: 'Review', requires_confirmation: true }],
    }))
    expect(text).toContain('default_permission_preset = "review"')
    expect(text).toContain('permission_skip_confirmations = true')
    expect(text).toContain('[[permission_presets]]')
    expect(text).toContain('name = "review"')
    expect(text).toContain('requires_confirmation = true')
  })
})

describe('技能详情目录', () => {
  it('skillDir 把 SKILL.md 文件路径还原成技能目录', () => {
    expect(skillDir('/tmp/home/skills/disk-check/SKILL.md')).toBe('/tmp/home/skills/disk-check')
  })

  it('单文件技能（<dir>/<name>.md）也能还原目录', () => {
    expect(skillDir('/tmp/home/skills/disk-check.md')).toBe('/tmp/home/skills')
  })

  it('空路径返回空串，详情页不渲染文件浏览器', () => {
    expect(skillDir('')).toBe('')
    expect(skillDir(undefined)).toBe('')
  })
})

describe('快照形状', () => {
  it('snapshot 不包含明文 api_key', () => {
    const snap = snapshot()
    expect(JSON.stringify(snap)).not.toContain('"api_key":"sk-')
    expect(snap.settings.api_key_set).toBe(true)
    expect(snap.roles.some((r) => r.active && r.editable)).toBe(true)
  })
})
