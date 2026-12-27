import { describe, expect, it } from 'vitest'
import {
  describeArgs,
  describeResult,
  formatBytes,
  headlineOf,
  isErrorLine,
  parseJsonObjectOrArray,
  summarizeToolArgs,
  tokenizeJson,
  toolHeadline,
} from './toolFormat'

describe('toolFormat: JSON 识别与摘要', () => {
  it('只把对象/数组当 JSON，纯文本不误判', () => {
    expect(parseJsonObjectOrArray('{"a":1}')?.pretty).toBe('{\n  "a": 1\n}')
    expect(parseJsonObjectOrArray('[1,2]')?.value).toEqual([1, 2])
    expect(parseJsonObjectOrArray('42')).toBeNull()
    expect(parseJsonObjectOrArray('"ok"')).toBeNull()
    expect(parseJsonObjectOrArray('=== RUN TestX\n--- PASS')).toBeNull()
    expect(parseJsonObjectOrArray('{bad json')).toBeNull()
  })

  it('描述参数/结果的规模', () => {
    expect(describeArgs('{"path":"a","offset":1,"limit":2}')).toBe('3 项')
    expect(describeArgs('{"a":1}')).toBe('1 项')
    expect(describeResult('{"code":0,"data":[1,2,3]}')).toBe('JSON · 2 字段')
    expect(describeResult('[1,2,3]')).toBe('JSON · 3 条')
    expect(describeResult('line1\nline2')).toContain('2 行')
  })

  it('字节格式化', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(20 * 1024 * 1024)).toBe('20.0 MB')
  })

  it('JSON token 分类', () => {
    const tokens = tokenizeJson('{\n  "a": "b",\n  "n": 1,\n  "ok": true,\n  "z": null\n}')
    const byText = new Map(tokens.map((token) => [token.text.trim(), token.kind]))
    expect(byText.get('"a":')).toBe('key')
    expect(byText.get('"b"')).toBe('string')
    expect(byText.get('1')).toBe('number')
    expect(byText.get('true')).toBe('boolean')
    expect(byText.get('null')).toBe('null')
  })
})

describe('toolFormat: 按工具摘要参数（majortom 工具名）', () => {
  it('Read：路径 + offset/limit（cortex 用 file_path）', () => {
    const summary = summarizeToolArgs('Read', '{"file_path":"src/app.ts","offset":450,"limit":80}')
    expect(summary?.primary).toEqual({ label: '路径', value: 'src/app.ts' })
    expect(summary?.items).toEqual([
      { label: '起始行', value: '450' },
      { label: '行数', value: '80' },
    ])
    expect(toolHeadline('Read', '{"file_path":"src/app.ts"}')).toBe('app.ts')
    // 小写别名（历史/无大小写变体）同样识别
    expect(summarizeToolArgs('read_file', '{"path":"a/b.go"}')?.primary).toEqual({ label: '路径', value: 'a/b.go' })
  })

  it('Bash：命令单独展示，其余字段变胶囊', () => {
    const summary = summarizeToolArgs(
      'Bash',
      '{"command":"go test ./...","timeout":120,"background":true,"description":"跑测试"}',
    )
    expect(summary?.command).toBe('go test ./...')
    expect(summary?.items).toContainEqual({ label: '超时', value: '120 秒' })
    expect(summary?.items).toContainEqual({ label: '后台', value: '是' })
    expect(summary?.items).toContainEqual({ label: '说明', value: '跑测试' })
  })

  it('Write / Edit：内容与替换规模', () => {
    const write = summarizeToolArgs('Write', '{"file_path":"a.md","content":"1\\n2\\n3"}')
    expect(write?.items).toEqual([{ label: '内容', value: '3 行 · 5 B' }])

    const edit = summarizeToolArgs(
      'Edit',
      '{"file_path":"a.md","old_string":"x","new_string":"y\\nz","replace_all":true}',
    )
    expect(edit?.items).toEqual([
      { label: '替换', value: '1 行 → 2 行' },
      { label: '范围', value: '全部匹配' },
    ])
  })

  it('Grep / Glob：关键词、目录与筛选条件', () => {
    expect(summarizeToolArgs('Grep', '{"pattern":"foo","path":"internal","glob":"*.go","-i":true}')?.items).toEqual([
      { label: '目录', value: 'internal' },
      { label: '包含', value: '*.go' },
      { label: '选项', value: '忽略大小写' },
    ])
    expect(summarizeToolArgs('Glob', '{"pattern":"**/*.go"}')?.primary).toEqual({ label: '模式', value: '**/*.go' })
  })

  it('question：结构化问题只显示第一问文本与题目数', () => {
    const summary = summarizeToolArgs(
      'question',
      '{"questions":[{"id":"scope","header":"范围","question":"要清理哪些数据？"},{"id":"b","header":"b","question":"另一个"}]}',
    )
    expect(summary?.primary).toEqual({ label: '提问', value: '要清理哪些数据？' })
    expect(summary?.items).toEqual([{ label: '题目', value: '2 个' }])
    // 遗留单字符串形态
    expect(summarizeToolArgs('question', '{"question":"要继续吗？"}')?.primary).toEqual({
      label: '提问',
      value: '要继续吗？',
    })
  })

  it('update_plan / memory / delegate_to_agent / mcp__ 工具', () => {
    expect(summarizeToolArgs('update_plan', '{"goal":"修 bug","status":"executing","steps":[{"title":"a"}]}')).toEqual({
      primary: { label: '目标', value: '修 bug' },
      items: [
        { label: '状态', value: 'executing' },
        { label: '步骤', value: '1 步' },
      ],
    })
    expect(summarizeToolArgs('memory', '{"action":"search","query":"部署","limit":5}')?.items).toEqual([
      { label: '关键词', value: '部署' },
    ])
    expect(summarizeToolArgs('delegate_to_agent', '{"action":"spawn","task":"调查磁盘","task_name":"disk"}')).toEqual({
      primary: { label: '子代理', value: '调查磁盘' },
      items: [
        { label: '操作', value: 'spawn' },
        { label: '名称', value: 'disk' },
      ],
    })
    expect(summarizeToolArgs('mcp__codegraph__codegraph_explore', '{"query":"x"}')?.primary).toEqual({
      label: 'MCP 工具',
      value: 'codegraph / codegraph_explore',
    })
  })

  it('嵌套未覆盖的参数退回完整 JSON 而不是悄悄丢字段', () => {
    expect(summarizeToolArgs('some_tool', '{"a":1}')).toBeNull()
    // update_plan 的 steps 已是摘要字段，但未覆盖的对象字段会导致退回
    expect(summarizeToolArgs('update_plan', '{"goal":"x","extra":{"a":1}}')).toBeNull()
    expect(summarizeToolArgs('Read', '{"file_path":"a","nested":{"x":1}}')).toBeNull()
  })

  it('headlineOf 优先用服务端 summary', () => {
    expect(headlineOf('Bash', '{"command":"ls"}', 'Bash(command=ls)')).toBe('Bash(command=ls)')
    expect(headlineOf('Bash', '{"command":"ls"}', '')).toBe('ls')
    expect(headlineOf('Bash', '{"command":"ls"}', undefined)).toBe('ls')
  })

  it('错误行识别', () => {
    expect(isErrorLine('--- PASS: TestX')).toBe(false)
    expect(isErrorLine('Error: connection refused')).toBe(true)
    expect(isErrorLine('command failed')).toBe(true)
    expect(isErrorLine('exit code 1')).toBe(true)
    expect(isErrorLine('fatal: not a git repository')).toBe(true)
  })
})
