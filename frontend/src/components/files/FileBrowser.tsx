/**
 * 通用文件浏览 / 预览组件。
 *
 * 两个导出：
 * - `FilePreview`：按文件类型渲染内容（Markdown 渲染、纯文本等宽、图片），
 *   并把 frontmatter 渲染成表格。可单独用于「只给内容、不给文件树」的场景。
 * - `FileBrowser`：左侧文件树（可展开目录）+ 右侧预览的完整浏览器，
 *   数据来自 `/api/files/{roots,list,read}`。
 *
 * 样式类名与 prototype-skills-roles.html 保持一致（.file-viewer / .skill-files-panel / .md-body）。
 */
import { useCallback, useEffect, useMemo, useState } from 'react'
import { ChevronDown, ChevronRight, FileText, FolderOpen, Image as ImageIcon } from 'lucide-react'
import { fetchFileContent, fetchFileList, fetchFileRoots } from '../../api'
import type { FileContent, FileEntry, FileRoot } from '../../types'
import { t } from '../../i18n'
import { FileIcon, FolderIcon } from '../FileIcon'
import { FilePreview, formatSize } from './FilePreview'

export { FilePreview, formatSize }

interface TreeState {
  /** 已展开的目录（相对 root 的路径）。 */
  open: Set<string>
  /** 目录路径 → 条目列表。 */
  entries: Map<string, FileEntry[]>
}

/** FileBrowser 是「文件树 + 预览」的完整浏览器。 */
export function FileBrowser({
  root,
  path,
  roots,
  onRootChange,
  height,
  absDir,
}: {
  /** 根目录 id（`home` / `workspace`）；不传则用 roots 的第一个。 */
  root?: string
  /** 初始打开的文件或目录（相对 root 的路径）。 */
  path?: string
  /** 可浏览的根列表；不传则自动拉取 `/api/files/roots`。 */
  roots?: FileRoot[]
  onRootChange?: (id: string) => void
  /** 内容区最大高度（px），默认 420。 */
  height?: number
  /**
   * 直接浏览一个绝对路径目录（如技能目录 `~/.claude/skills/foo`）。
   * 传入时忽略 `root`，用 `root="abs"` 约定让后端按绝对路径解析。
   */
  absDir?: string
}) {
  const [autoRoots, setAutoRoots] = useState<FileRoot[]>([])
  const [rootID, setRootID] = useState(root ?? '')
  const [tree, setTree] = useState<TreeState>({ open: new Set(), entries: new Map() })
  const [active, setActive] = useState<string>('')
  const [file, setFile] = useState<FileContent | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  const rootList = roots ?? autoRoots
  const effectiveRoot = absDir ? 'abs' : rootID || root || rootList[0]?.id || ''

  useEffect(() => {
    if (roots) return
    let alive = true
    void fetchFileRoots()
      .then((r) => { if (alive) setAutoRoots(r) })
      .catch((e) => { if (alive) setError(e instanceof Error ? e.message : String(e)) })
    return () => { alive = false }
  }, [roots])

  const loadDir = useCallback(async (rid: string, dir: string) => {
    try {
      const listing = await fetchFileList(rid, dir)
      setTree((prev) => {
        const entries = new Map(prev.entries)
        entries.set(dir, listing.entries)
        const open = new Set(prev.open)
        open.add(dir)
        return { open, entries }
      })
      setError('')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }, [])

  // 根变化时重置并加载顶层目录。
  useEffect(() => {
    if (!effectiveRoot) return
    setTree({ open: new Set(), entries: new Map() })
    setActive('')
    setFile(null)
    void loadDir(effectiveRoot, absDir ?? '')
  }, [effectiveRoot, absDir, loadDir])

  // 外部指定的初始路径：文件则直接读，目录则展开。
  useEffect(() => {
    if (!effectiveRoot || !path) return
    let alive = true
    void (async () => {
      try {
        const c = await fetchFileContent(effectiveRoot, path)
        if (!alive) return
        setFile(c)
        setActive(path)
      } catch {
        // 可能是目录：忽略，由用户手动展开。
      }
    })()
    return () => { alive = false }
  }, [effectiveRoot, path])

  const toggleDir = (entry: FileEntry) => {
    const isOpen = tree.open.has(entry.path)
    if (isOpen) {
      setTree((prev) => {
        const open = new Set(prev.open)
        open.delete(entry.path)
        return { ...prev, open }
      })
      return
    }
    void loadDir(effectiveRoot, entry.path)
  }

  const openFile = async (entry: FileEntry) => {
    setActive(entry.path)
    setLoading(true)
    try {
      const c = await fetchFileContent(effectiveRoot, entry.path)
      setFile(c)
      setError('')
    } catch (e) {
      setFile(null)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }

  const rows = useMemo(() => renderRows(tree, ''), [tree])

  const pickRoot = (id: string) => {
    setRootID(id)
    onRootChange?.(id)
  }

  return (
    <div className="file-viewer" style={height ? { ['--file-viewer-max' as string]: `${height}px` } : undefined}>
      <div className="file-viewer-head">
        <div className="file-viewer-title">
          {file ? <FileIcon path={file.name} /> : <FileText size={13} />}
          <strong>{file?.name || t('未选择文件')}</strong>
          {file && <span>{formatSize(file.size)}</span>}
        </div>
        {rootList.length > 1 && (
          <div className="file-root-switch">
            {rootList.map((r) => (
              <button
                key={r.id}
                type="button"
                className={`pick-skill${r.id === effectiveRoot ? ' on' : ''}`}
                onClick={() => pickRoot(r.id)}
              >
                {r.name}
              </button>
            ))}
          </div>
        )}
      </div>

      <div className="skill-files-panel">
        <div className="skill-files-scroll">
          {rows.length === 0 && <div className="field-hint">{t('（空目录）')}</div>}
          {rows.map((row) => (
            <button
              key={row.entry.path}
              type="button"
              className={`skill-file-row${row.entry.path === active ? ' active' : ''}`}
              style={{ paddingLeft: 6 + row.depth * 12 }}
              onClick={() => (row.entry.is_dir ? toggleDir(row.entry) : void openFile(row.entry))}
              title={row.entry.path}
            >
              {row.entry.is_dir ? (
                <>
                  {tree.open.has(row.entry.path)
                    ? <ChevronDown size={13} />
                    : <ChevronRight size={13} />}
                  <FolderIcon open={tree.open.has(row.entry.path)} size={13} />
                </>
              ) : (
                <FileIcon path={row.entry.name} size={13} />
              )}
              <span className="skill-file-label">{row.entry.name}</span>
              {!row.entry.is_dir && row.entry.size > 0 && (
                <span className="skill-file-size">{formatSize(row.entry.size)}</span>
              )}
            </button>
          ))}
        </div>
      </div>

      {error && <div className="md-body file-preview-error">{error}</div>}
      {!error && loading && <div className="md-body">{t('加载中…')}</div>}
      {!error && !loading && file && (
        <FilePreview
          content={file.content}
          name={file.name}
          rawUrl={rawFileUrl(effectiveRoot, file.path)}
          baseHref={rawBaseHref(effectiveRoot, file.path)}
        />
      )}
      {!error && !loading && !file && (
        <div className="md-body file-preview-empty">
          {t('从左侧选择一个文件查看内容')}
        </div>
      )}
    </div>
  )
}

interface Row {
  entry: FileEntry
  depth: number
}

/** 图片等二进制文件的原始内容地址。 */
function rawFileUrl(root: string, path: string): string {
  const q = new URLSearchParams({ root, path })
  return `/api/files/raw?${q.toString()}`
}

/**
 * HTML 预览的 `<base href>`：文件所在目录的 raw 地址。
 *
 * 后端 `/api/files/raw` 只接受文件路径（目录会 404），所以这里用一个
 * 目录内的相对路径（`dir/../`）让浏览器的 URL 解析落到目录本身，
 * 同目录的 CSS / JS / 图片才能被 iframe 解析到。
 */
function rawBaseHref(root: string, path: string): string {
  const slash = path.lastIndexOf('/')
  const dir = slash > 0 ? path.slice(0, slash) : ''
  const name = slash >= 0 ? path.slice(slash + 1) : path
  const q = new URLSearchParams({ root, path: dir ? `${dir}/${name}/../` : `${name}/../` })
  return `/api/files/raw?${q.toString()}`
}

/** 把已加载的目录树拍平成带缩进的行。 */
function renderRows(tree: TreeState, dir: string, depth = 0): Row[] {
  const list = tree.entries.get(dir)
  if (!list) return []
  const out: Row[] = []
  for (const entry of list) {
    out.push({ entry, depth })
    if (entry.is_dir && tree.open.has(entry.path)) {
      out.push(...renderRows(tree, entry.path, depth + 1))
    }
  }
  return out
}

/** 供外部复用的图标导出（避免重复 import）。 */
export { FolderOpen, ImageIcon }
