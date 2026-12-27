/**
 * 文件 / 文件夹图标 —— 参照 VS Code（Seti 文件图标主题 + vscode-icons）风格：
 * 彩色实心页面 + 折角 + 按扩展名区分的语言/类型标识。
 *
 * UI 图标统一用 Lucide 线性描边，这些则故意保持彩色实心，
 * 用于工具轨迹、路径、工作目录等「文件系统对象」出现的位置。
 */
import type { ReactNode } from 'react'

export type FileIconKind =
  | 'ts' | 'tsx' | 'js' | 'jsx' | 'json' | 'go' | 'py' | 'md'
  | 'css' | 'scss' | 'html' | 'xml' | 'yaml' | 'toml' | 'sh'
  | 'sql' | 'rs' | 'java' | 'c' | 'cpp' | 'cs' | 'php' | 'rb'
  | 'swift' | 'kt' | 'vue' | 'svelte' | 'lua' | 'dart'
  | 'lock' | 'git' | 'docker' | 'make' | 'env'
  | 'image' | 'pdf' | 'archive' | 'text' | 'file'

const PAGE = 'M3.2 1.4h5.6L13 5.2V14a.8.8 0 0 1-.8.8H3.2a.8.8 0 0 1-.8-.8V2.2a.8.8 0 0 1 .8-.8z'
const FOLD = 'M8.8 1.4v3a.8.8 0 0 0 .8.8H13z'

const mark = (text: string, fill = '#fff', size = 5.2, x = 7.4, y = 12.3) => (
  <text
    x={x}
    y={y}
    textAnchor="middle"
    fill={fill}
    fontSize={size}
    fontWeight="800"
    fontFamily="ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"
    letterSpacing="-.3"
  >
    {text}
  </text>
)

const linesGlyph = (
  <>
    <rect x="4.4" y="7.9" width="6" height="1" rx=".5" fill="#fff" opacity=".92" />
    <rect x="4.4" y="10" width="6" height="1" rx=".5" fill="#fff" opacity=".92" />
    <rect x="4.4" y="12.1" width="4" height="1" rx=".5" fill="#fff" opacity=".92" />
  </>
)

const imageGlyph = (
  <>
    <circle cx="10" cy="8.3" r="1.1" fill="#fff" />
    <path d="M3.8 13.5 7 9.7l2.1 2.4 1.4-1.5 2.7 2.9z" fill="#fff" />
  </>
)

const lockGlyph = (
  <>
    <rect x="4.8" y="8.8" width="5.2" height="4.2" rx="1" fill="#fff" />
    <path d="M6.1 8.8V7.5a1.9 1.9 0 0 1 3.8 0v1.3" fill="none" stroke="#fff" strokeWidth="1.1" />
  </>
)

const gitGlyph = (
  <>
    <circle cx="5.4" cy="7.4" r="1.3" fill="#fff" />
    <circle cx="9.6" cy="7.4" r="1.3" fill="#fff" />
    <circle cx="5.4" cy="12.3" r="1.3" fill="#fff" />
    <path d="M5.4 8.7v2.3M9.6 8.7c0 1.4-.9 2-2.4 2.2" fill="none" stroke="#fff" strokeWidth="1.1" strokeLinecap="round" />
  </>
)

const dockerGlyph = (
  <>
    <rect x="3.5" y="9.4" width="2.2" height="1.7" rx=".35" fill="#fff" />
    <rect x="6.1" y="9.4" width="2.2" height="1.7" rx=".35" fill="#fff" />
    <rect x="8.7" y="9.4" width="2.2" height="1.7" rx=".35" fill="#fff" />
    <rect x="6.1" y="7.4" width="2.2" height="1.7" rx=".35" fill="#fff" />
    <rect x="8.7" y="7.4" width="2.2" height="1.7" rx=".35" fill="#fff" />
    <path d="M2.8 11.6h10.6c-.2 1.3-1.1 2-2.7 2H3.9c-.7 0-1.1-.7-1.1-2z" fill="#fff" opacity=".92" />
  </>
)

const sqlGlyph = (
  <>
    <ellipse cx="7.4" cy="8.1" rx="3" ry="1.3" fill="#fff" />
    <path d="M4.4 8.1v3.5c0 .8 1.3 1.4 3 1.4s3-.6 3-1.4V8.1c0 .8-1.3 1.4-3 1.4S4.4 8.9 4.4 8.1z" fill="#fff" opacity=".86" />
  </>
)

interface Palette {
  color: string
  fold?: string
  glyph: ReactNode
}

const PALETTES: Record<FileIconKind, Palette> = {
  ts: { color: '#3178c6', fold: '#225a96', glyph: mark('TS') },
  tsx: { color: '#3178c6', fold: '#225a96', glyph: mark('TS') },
  js: { color: '#f0db4f', fold: '#cdbb3c', glyph: mark('JS', '#1f2328') },
  jsx: { color: '#f0db4f', fold: '#cdbb3c', glyph: mark('JS', '#1f2328') },
  json: { color: '#e8a317', fold: '#c4880f', glyph: mark('{}', '#fff', 5.5) },
  go: { color: '#00add8', fold: '#008bb0', glyph: mark('GO', '#fff', 4.7) },
  py: { color: '#3776ab', fold: '#ffd43b', glyph: mark('Py') },
  md: {
    color: '#519aba',
    fold: '#3d7a94',
    glyph: (
      <>
        {mark('M', '#fff', 5.2, 6.2, 12.1)}
        <path d="M9.4 8.1v4.2m0 0-1.5-1.5m1.5 1.5 1.5-1.5" fill="none" stroke="#fff" strokeWidth="1" strokeLinecap="round" strokeLinejoin="round" />
      </>
    ),
  },
  css: { color: '#42a5f5', fold: '#2f83c8', glyph: mark('#', '#fff', 6) },
  scss: { color: '#cf649a', fold: '#ad4a7c', glyph: mark('S') },
  html: { color: '#e44d26', fold: '#bd3a16', glyph: mark('<>', '#fff', 5) },
  xml: { color: '#e44d26', fold: '#bd3a16', glyph: mark('<>', '#fff', 5) },
  yaml: { color: '#cb171e', fold: '#a20f15', glyph: mark('Y') },
  toml: { color: '#b45309', fold: '#8f4007', glyph: mark('=', '#fff', 6) },
  sh: { color: '#4eaa25', fold: '#3b871a', glyph: mark('>_', '#fff', 4.4) },
  sql: { color: '#e38c00', fold: '#bb7000', glyph: sqlGlyph },
  rs: { color: '#ce422b', fold: '#a6321e', glyph: mark('R') },
  java: { color: '#e76f00', fold: '#bd5800', glyph: mark('J') },
  c: { color: '#659ad2', fold: '#4a7db4', glyph: mark('C') },
  cpp: { color: '#659ad2', fold: '#4a7db4', glyph: mark('C+', '#fff', 4.5) },
  cs: { color: '#68217a', fold: '#4d145b', glyph: mark('C#', '#fff', 4.4) },
  php: { color: '#8892bf', fold: '#656fa0', glyph: mark('P') },
  rb: { color: '#cc342d', fold: '#a32520', glyph: mark('R') },
  swift: { color: '#f05138', fold: '#cc3721', glyph: mark('S') },
  kt: { color: '#a97bff', fold: '#8658db', glyph: mark('K') },
  vue: { color: '#42b883', fold: '#2e9165', glyph: mark('V') },
  svelte: { color: '#ff3e00', fold: '#d62d00', glyph: mark('S') },
  lua: { color: '#2c2d72', fold: '#1d1e57', glyph: mark('L') },
  dart: { color: '#0175c2', fold: '#005a96', glyph: mark('D') },
  lock: { color: '#8b949e', fold: '#6e7781', glyph: lockGlyph },
  git: { color: '#f14e32', fold: '#c9371d', glyph: gitGlyph },
  docker: { color: '#2496ed', fold: '#1477c4', glyph: dockerGlyph },
  make: { color: '#6b7280', fold: '#4f5661', glyph: mark('M') },
  env: { color: '#5b8c5a', fold: '#436d42', glyph: mark('ENV', '#fff', 3.5) },
  image: { color: '#8b5cf6', fold: '#6d3fd4', glyph: imageGlyph },
  pdf: { color: '#e5252a', fold: '#b8181c', glyph: mark('PDF', '#fff', 3.6) },
  archive: { color: '#a16207', fold: '#7b4a04', glyph: mark('ZIP', '#fff', 3.5) },
  text: { color: '#6b7280', fold: '#4f5661', glyph: linesGlyph },
  file: { color: '#7c8696', fold: '#5f6876', glyph: linesGlyph },
}

const KIND_BY_EXT: Record<string, FileIconKind> = {
  ts: 'ts', mts: 'ts', cts: 'ts',
  tsx: 'tsx',
  js: 'js', mjs: 'js', cjs: 'js',
  jsx: 'jsx',
  json: 'json', jsonc: 'json',
  go: 'go',
  py: 'py', pyi: 'py', pyw: 'py',
  md: 'md', mdx: 'md', markdown: 'md',
  css: 'css',
  scss: 'scss', sass: 'scss', less: 'scss',
  html: 'html', htm: 'html',
  xml: 'xml', xslt: 'xml',
  yml: 'yaml', yaml: 'yaml',
  toml: 'toml', ini: 'toml', conf: 'toml', cfg: 'toml',
  sh: 'sh', bash: 'sh', zsh: 'sh', fish: 'sh', ksh: 'sh',
  sql: 'sql',
  rs: 'rs',
  java: 'java', jar: 'java',
  c: 'c',
  h: 'c',
  cpp: 'cpp', cc: 'cpp', cxx: 'cpp', hpp: 'cpp', hh: 'cpp',
  cs: 'cs',
  php: 'php',
  rb: 'rb',
  swift: 'swift',
  kt: 'kt', kts: 'kt',
  vue: 'vue',
  svelte: 'svelte',
  lua: 'lua',
  dart: 'dart',
  lock: 'lock',
  png: 'image', jpg: 'image', jpeg: 'image', gif: 'image', webp: 'image',
  bmp: 'image', ico: 'image', avif: 'image', svg: 'image',
  pdf: 'pdf',
  zip: 'archive', tar: 'archive', gz: 'archive', rar: 'archive', '7z': 'archive',
  txt: 'text', log: 'text',
}

/** 按文件名选择文件图标类型；未知扩展名回退到通用文件图标。 */
export function fileIconKind(filePath: string): FileIconKind {
  const base = (filePath.split(/[\\/]/).pop() ?? '').toLowerCase()
  if (!base) return 'file'
  if (base === 'dockerfile' || base.startsWith('dockerfile.') || /^docker-compose\.(ya?ml)$/.test(base)) return 'docker'
  if (base === 'makefile' || base === 'gnumakefile') return 'make'
  if (base === 'go.mod' || base === 'go.sum') return 'go'
  if (base === '.gitignore' || base === '.gitattributes' || base === '.gitmodules' || base === '.gitconfig') return 'git'
  if (base === '.env' || base.startsWith('.env.')) return 'env'
  if (base === 'package-lock.json' || base === 'pnpm-lock.yaml' || base === 'npm-shrinkwrap.json') return 'lock'
  if (base === 'readme' || base === 'license' || base === 'licence') return 'md'
  const dot = base.lastIndexOf('.')
  if (dot <= 0) return 'file'
  return KIND_BY_EXT[base.slice(dot + 1)] ?? 'file'
}

export function FileIcon({
  path,
  name,
  size = 14,
  className,
}: {
  /** 文件路径（取最后一段匹配扩展名）；也可以直接传 name。 */
  path?: string
  name?: string
  size?: number
  className?: string
}) {
  const kind = fileIconKind(name ?? path ?? '')
  const palette = PALETTES[kind]
  return (
    <svg
      className={`file-icon file-icon-${kind}${className ? ` ${className}` : ''}`}
      width={size}
      height={size}
      viewBox="0 0 16 16"
      aria-hidden="true"
      focusable="false"
    >
      <path d={PAGE} fill={palette.color} />
      <path d={FOLD} fill={palette.fold ?? '#fff'} opacity={palette.fold ? 1 : 0.3} />
      {palette.glyph}
    </svg>
  )
}

export function FolderIcon({
  open = false,
  size = 14,
  className,
}: {
  open?: boolean
  size?: number
  className?: string
}) {
  return (
    <svg
      className={`file-icon folder-icon${open ? ' is-open' : ''}${className ? ` ${className}` : ''}`}
      width={size}
      height={size}
      viewBox="0 0 16 16"
      aria-hidden="true"
      focusable="false"
    >
      {open ? (
        <>
          <path d="M1.5 4a1 1 0 0 1 1-1h3.2l1.5 1.6h6.3a1 1 0 0 1 1 1V7h-13z" fill="#c19049" />
          <path d="M2.2 7h12.1a.7.7 0 0 1 .69.82l-.95 6a1 1 0 0 1-.99.85H2.2a1 1 0 0 1-1-1V8a1 1 0 0 1 1-1z" fill="#e8b96b" />
        </>
      ) : (
        <>
          <path d="M1.5 4a1 1 0 0 1 1-1h3.2l1.5 1.6h6.3a1 1 0 0 1 1 1v1.2h-13z" fill="#c19049" />
          <path d="M1.5 6.8h13V12a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1z" fill="#dcb67a" />
        </>
      )}
    </svg>
  )
}
