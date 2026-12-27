import { describe, expect, it } from 'vitest'
import { renderToString } from 'react-dom/server'
import { FileIcon, FolderIcon, fileIconKind } from './FileIcon'

describe('文件 / 文件夹图标', () => {
  it('按扩展名和特殊文件名映射图标类型', () => {
    expect(fileIconKind('internal/app/x.go')).toBe('go')
    expect(fileIconKind('src/App.tsx')).toBe('tsx')
    expect(fileIconKind('README.md')).toBe('md')
    expect(fileIconKind('go.mod')).toBe('go')
    expect(fileIconKind('Dockerfile')).toBe('docker')
    expect(fileIconKind('package-lock.json')).toBe('lock')
    expect(fileIconKind('.env.local')).toBe('env')
    expect(fileIconKind('unknown.xyz')).toBe('file')
    expect(fileIconKind('')).toBe('file')
  })

  it('渲染彩色 SVG（带类型 class）与文件夹图标', () => {
    const file = renderToString(<FileIcon path="a/b/main.go" />)
    expect(file).toContain('file-icon file-icon-go')
    expect(file).toContain('<svg')
    expect(file).toContain('#00add8')
    const dir = renderToString(<FolderIcon open />)
    expect(dir).toContain('folder-icon is-open')
    expect(dir).toContain('#e8b96b')
  })
})
