import { describe, expect, it } from 'vitest'
import {
  detectCsvDelimiter,
  highlightLangFor,
  highlightLine,
  htmlPreviewSrcdoc,
  imageDataUrl,
  isCsvPreviewFile,
  logLineLevel,
  outputText,
  parseCsvText,
  parseIpynb,
  parseJsonTree,
  parseStructuredTree,
  parseTomlTree,
  parseYamlTree,
  previewKindFor,
  splitFrontmatter,
  stripAnsi,
} from './preview'

describe('previewKindFor', () => {
  it('按扩展名判定预览类型', () => {
    expect(previewKindFor('README.md')).toBe('markdown')
    expect(previewKindFor('a/b/config.json')).toBe('json')
    expect(previewKindFor('data.CSV')).toBe('csv')
    expect(previewKindFor('nb.ipynb')).toBe('ipynb')
    expect(previewKindFor('app.log')).toBe('log')
    expect(previewKindFor('icon.svg')).toBe('svg')
    expect(previewKindFor('index.html')).toBe('html')
    expect(previewKindFor('shot.png')).toBe('image')
    expect(previewKindFor('main.go')).toBe('text')
    expect(previewKindFor('report.pdf')).toBe('pdf')
    expect(previewKindFor('config.yaml')).toBe('yaml')
    expect(previewKindFor('config.yml')).toBe('yaml')
    expect(previewKindFor('Cargo.toml')).toBe('yaml')
  })
})

describe('splitFrontmatter', () => {
  it('拆出 frontmatter 键值对', () => {
    const { meta, body } = splitFrontmatter('---\nname: x\nkind: skill\n---\n# 标题\n')
    expect(meta).toEqual([
      ['name', 'x'],
      ['kind', 'skill'],
    ])
    expect(body).toBe('# 标题\n')
  })

  it('没有 frontmatter 时原样返回', () => {
    const { meta, body } = splitFrontmatter('# 标题')
    expect(meta).toEqual([])
    expect(body).toBe('# 标题')
  })
})

describe('CSV', () => {
  it('识别 csv / tsv', () => {
    expect(isCsvPreviewFile('a.csv')).toBe(true)
    expect(isCsvPreviewFile('a.TSV')).toBe(true)
    expect(isCsvPreviewFile('a.txt')).toBe(false)
  })

  it('tsv 固定制表符，csv 按首行统计', () => {
    expect(detectCsvDelimiter('a\tb\n1\t2', 'x.tsv')).toBe('\t')
    expect(detectCsvDelimiter('a;b;c\n1;2;3', 'x.csv')).toBe(';')
    expect(detectCsvDelimiter('a,b\n1,2', 'x.csv')).toBe(',')
  })

  it('引号内的分隔符与换行被保留', () => {
    const rows = parseCsvText('a,b\n"x,1","y\n2"\n', ',')
    expect(rows).toEqual([
      ['a', 'b'],
      ['x,1', 'y\n2'],
    ])
  })

  it('转义的双引号还原为一个引号', () => {
    expect(parseCsvText('"a""b"', ',')).toEqual([['a"b']])
  })

  it('末尾空行不产生空记录', () => {
    expect(parseCsvText('a,b\n\n', ',')).toEqual([['a', 'b']])
  })
})

describe('parseJsonTree', () => {
  it('把对象展开成节点树', () => {
    const { root } = parseJsonTree('{"a":1,"b":[true,null],"c":{"d":"x"}}')
    expect(root?.type).toBe('object')
    expect(root?.count).toBe(3)
    const [a, b, c] = root!.children!
    expect(a).toMatchObject({ key: 'a', type: 'number', value: '1' })
    expect(b.type).toBe('array')
    expect(b.children!.map((n) => n.type)).toEqual(['boolean', 'null'])
    expect(c.children![0]).toMatchObject({ key: 'd', type: 'string', value: '"x"' })
  })

  it('非法 JSON 返回错误', () => {
    const { root, error } = parseJsonTree('{oops')
    expect(root).toBeNull()
    expect(error).toBeTruthy()
  })
})

describe('parseIpynb', () => {
  const notebook = JSON.stringify({
    nbformat: 4,
    metadata: { kernelspec: { language: 'python' } },
    cells: [
      { cell_type: 'markdown', source: ['# 标题\n'] },
      {
        cell_type: 'code',
        execution_count: 2,
        source: 'print(1)',
        outputs: [
          { output_type: 'stream', name: 'stdout', text: ['1\n'] },
          { output_type: 'execute_result', data: { 'text/plain': ['2'] } },
        ],
      },
    ],
  })

  it('解析单元与输出', () => {
    const parsed = parseIpynb(notebook)
    expect(parsed.status).toBe('ok')
    expect(parsed.language).toBe('python')
    expect(parsed.cells).toHaveLength(2)
    expect(parsed.cells[0]).toMatchObject({ type: 'markdown', source: '# 标题\n' })
    expect(parsed.cells[1]).toMatchObject({ type: 'code', executionCount: 2, language: 'python' })
    expect(parsed.cells[1].outputs.map((o) => o.kind)).toEqual(['stream', 'result'])
    expect(outputText(parsed.cells[1].outputs[0])).toBe('1\n')
  })

  it('支持 nbformat 3 的 worksheets 布局', () => {
    const v3 = JSON.stringify({
      nbformat: 3,
      worksheets: [{ cells: [{ cell_type: 'heading', level: 2, source: '标题' }] }],
    })
    const parsed = parseIpynb(v3)
    expect(parsed.status).toBe('ok')
    expect(parsed.cells[0].source).toBe('## 标题')
  })

  it('非法 JSON 与未知版本有明确状态', () => {
    expect(parseIpynb('{').status).toBe('invalid-json')
    expect(parseIpynb('{"nbformat":9,"cells":[]}').status).toBe('unsupported-version')
    expect(parseIpynb('{"nbformat":4}').status).toBe('unsupported-shape')
  })

  it('位图输出转 data URL，ANSI 被剥离', () => {
    const out = {
      kind: 'display' as const,
      mime: 'image/png',
      data: 'AAA',
      bundle: {},
    }
    expect(imageDataUrl(out)).toBe('data:image/png;base64,AAA')
    expect(stripAnsi('\u001b[31merr\u001b[0m')).toBe('err')
  })
})

describe('logLineLevel', () => {
  it('按关键字判定级别', () => {
    expect(logLineLevel('2024 ERROR boom')).toBe('error')
    expect(logLineLevel('WARN slow')).toBe('warn')
    expect(logLineLevel('INFO ok')).toBe('info')
    expect(logLineLevel('DEBUG x')).toBe('debug')
    expect(logLineLevel('plain text')).toBe('plain')
  })
})

describe('htmlPreviewSrcdoc', () => {
  it('给已有 head 注入 base', () => {
    expect(htmlPreviewSrcdoc('<html><head><title>x</title></head></html>')).toContain(
      '<head><base target="_blank">',
    )
  })

  it('没有 head 时补一个', () => {
    expect(htmlPreviewSrcdoc('<p>hi</p>')).toContain('<base target="_blank">')
  })

  it('传入 baseHref 时写进 base 标签', () => {
    expect(htmlPreviewSrcdoc('<p>hi</p>', '/api/files/raw?root=home&path=dir/a%2F..')).toContain(
      '<base href="/api/files/raw?root=home&path=dir/a%2F.." target="_blank">',
    )
  })
})

describe('parseYamlTree', () => {
  it('解析缩进映射与行内数组', () => {
    const { root } = parseYamlTree('name: demo\nlist:\n  - a\n  - b\nnum: 3\nflag: true\n')
    expect(root?.children?.map((c) => c.key)).toEqual(['name', 'list', 'num', 'flag'])
    const list = root?.children?.find((c) => c.key === 'list')
    expect(list?.type).toBe('array')
    expect(list?.children?.map((c) => c.value)).toEqual(['a', 'b'])
    expect(root?.children?.find((c) => c.key === 'num')?.value).toBe('3')
    expect(root?.children?.find((c) => c.key === 'flag')?.value).toBe('true')
  })

  it('去掉注释但保留引号内的 #', () => {
    const { root } = parseYamlTree('url: "http://x#y" # 注释\n')
    expect(root?.children?.[0]?.value).toBe('http://x#y')
  })
})

describe('parseTomlTree', () => {
  it('解析表头与键值', () => {
    const { root } = parseTomlTree('[server]\nport = 8080\nname = "api"\n')
    const server = root?.children?.find((c) => c.key === 'server')
    expect(server?.type).toBe('object')
    expect(server?.children?.find((c) => c.key === 'port')?.value).toBe('8080')
    expect(server?.children?.find((c) => c.key === 'name')?.value).toBe('api')
  })

  it('按扩展名选择解析器', () => {
    expect(parseStructuredTree('a.toml', 'x = 1').root?.children?.[0]?.key).toBe('x')
    expect(parseStructuredTree('a.yaml', 'x: 1').root?.children?.[0]?.key).toBe('x')
  })
})

describe('highlightLine', () => {
  it('拆出关键字 / 字符串 / 数字 / 注释', () => {
    const toks = highlightLine('func main() { // hi', 'go')
    expect(toks.some((x) => x.cls === 'tok-keyword' && x.text === 'func')).toBe(true)
    expect(toks.some((x) => x.cls === 'tok-comment' && x.text.includes('// hi'))).toBe(true)
    const str = highlightLine('s := "a b"', 'go')
    expect(str.some((x) => x.cls === 'tok-string' && x.text === '"a b"')).toBe(true)
  })

  it('按扩展名推断语言', () => {
    expect(highlightLangFor('main.go')).toBe('go')
    expect(highlightLangFor('a/b/app.tsx')).toBe('ts')
    expect(highlightLangFor('Dockerfile')).toBe('dockerfile')
    expect(highlightLangFor('unknown.xyz')).toBe('')
  })
})
