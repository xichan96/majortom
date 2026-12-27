/**
 * 代码高亮（极简 token 扫描）。
 *
 * 从 `preview.ts` 拆出，避免单文件超过 800 行上限；纯函数，不碰 DOM。
 */

/* ------------------------------------------------------------- 代码高亮 */

/** 高亮分段：`cls` 为空表示普通文本。 */
export interface HighlightToken {
  cls: string
  text: string
}

const CODE_KEYWORDS =
  /^(func|package|import|return|if|else|for|range|switch|case|default|break|continue|defer|go|chan|select|struct|interface|type|var|const|map|nil|true|false|class|def|from|as|with|try|except|finally|raise|lambda|yield|async|await|pass|let|const|function|export|new|this|typeof|instanceof|null|undefined|public|private|protected|static|void|int|string|bool|float|double|char|long|short|byte|extends|implements|throw|catch|while|do|in|is|not|and|or|None|True|False|fn|pub|use|mod|impl|trait|match|where|mut|self|Self|enum|macro_rules|unsafe|extern|crate|super)$/

const CODE_TYPES =
  /^(string|number|boolean|any|unknown|never|object|symbol|bigint|int|int32|int64|uint|uint32|uint64|float32|float64|byte|rune|error|interface|struct|class|enum|trait|type|void|Vec|Option|Result|String|Box|Arc|Rc|HashMap|HashSet|Array|Map|Set|Promise)$/

/**
 * 极简语法高亮：注释 / 字符串 / 数字 / 关键字 / 类型 / 函数名。
 *
 * 不引入 highlight.js 之类的依赖（前端 dist 体积与 CSP 都敏感），
 * 用一次正则扫描把一行拆成带 class 的分段，交给 React 渲染。
 */
export function highlightLine(line: string, lang: string): HighlightToken[] {
  const hashComment = /^(sh|bash|zsh|shell|py|python|rb|ruby|yaml|yml|toml|conf|ini|dockerfile|makefile)$/.test(lang)
  const tokens: HighlightToken[] = []
  let rest = line
  const push = (cls: string, text: string) => {
    if (text !== '') tokens.push({ cls, text })
  }

  // 注释先于 token 扫描：注释里的内容不再着色（否则 `// func` 会变成关键字）
  const commentRe = hashComment ? /(^|\s)(#.*)$/ : /(\/\/.*$)/
  const cm = rest.match(commentRe)
  if (cm) {
    const idx = cm.index ?? 0
    const comment = rest.slice(idx)
    if (comment.trimStart().startsWith('#') || comment.trimStart().startsWith('//')) {
      // 注释前的部分继续走 token 扫描，注释本身单独成段
      const tail = comment
      rest = rest.slice(0, idx)
      scan(rest)
      push('tok-comment', tail)
      return tokens
    }
  }

  scan(rest)
  return tokens

  function scan(src: string) {
    const re = /("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|`(?:[^`\\]|\\.)*`)|(\b\d+(?:\.\d+)?\b)|([A-Za-z_$][\w$]*)/g
    let last = 0
    let m: RegExpExecArray | null
    while ((m = re.exec(src)) !== null) {
      if (m.index > last) push('', src.slice(last, m.index))
      const word = m[0]
      if (m[1] !== undefined) push('tok-string', word)
      else if (m[2] !== undefined) push('tok-number', word)
      else if (CODE_KEYWORDS.test(word)) push('tok-keyword', word)
      else if (CODE_TYPES.test(word)) push('tok-type', word)
      else if (src[re.lastIndex] === '(') push('tok-fn', word)
      else push('', word)
      last = re.lastIndex
    }
    if (last < src.length) push('', src.slice(last))
  }
}

/** 按扩展名推断高亮语言（未知返回空串 → 不高亮）。 */
export function highlightLangFor(name: string): string {
  const base = (name.split(/[\\/]/).pop() ?? '').toLowerCase()
  const ext = base.includes('.') ? base.slice(base.lastIndexOf('.') + 1) : ''
  const map: Record<string, string> = {
    go: 'go',
    js: 'js',
    jsx: 'js',
    mjs: 'js',
    cjs: 'js',
    ts: 'ts',
    tsx: 'ts',
    py: 'python',
    rb: 'ruby',
    rs: 'rust',
    java: 'java',
    kt: 'kotlin',
    swift: 'swift',
    c: 'c',
    h: 'c',
    cc: 'cpp',
    cpp: 'cpp',
    hpp: 'cpp',
    cs: 'csharp',
    php: 'php',
    sh: 'bash',
    bash: 'bash',
    zsh: 'bash',
    sql: 'sql',
    css: 'css',
    scss: 'css',
    less: 'css',
    json: 'json',
    yml: 'yaml',
    yaml: 'yaml',
    toml: 'toml',
    xml: 'xml',
    html: 'html',
    htm: 'html',
    vue: 'vue',
    svelte: 'svelte',
    md: 'markdown',
  }
  if (ext && map[ext]) return map[ext]
  if (base === 'dockerfile') return 'dockerfile'
  if (base === 'makefile') return 'makefile'
  return ''
}
