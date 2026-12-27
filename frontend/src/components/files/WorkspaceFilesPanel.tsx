/**
 * 工作区文件面板（右侧抽屉）。
 *
 * 复用 Inspector 的右侧停靠外壳（`.inspector` + `.agent-content` 的布局 class），
 * 内部按「文件列表 → 文件详情」展示工作区目录内容：
 * - 列表：`/api/files/list` 逐层展开目录；
 * - 详情：`/api/files/read` 读取内容，按类型渲染（Markdown / 图片 / 纯文本）。
 *
 * 数据层与 `components/files/FileBrowser.tsx` 共用同一组 API 与工具函数。
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ChevronDown, ChevronRight, FileMinus, FilePen, FilePlus, FileSymlink, FileText, FolderTree, GitCompare, PanelLeftClose, PanelLeftOpen, RefreshCw, X } from 'lucide-react'
import { fetchFileChanges, fetchFileContent, fetchFileDiff, fetchFileList } from '../../api'
import type { ChangedFile, FileContent, FileDiff, FileEntry } from '../../types'
import { t } from '../../i18n'
import { FileIcon, FolderIcon } from '../FileIcon'
import { FileDiffView } from './FileDiffView'
import { FilePreview, formatSize } from './FilePreview'
import { InspectorResizer } from '../../inspector/InspectorResizer'
import { resizerEnabled, type LayoutMode } from '../../inspector/breakpoints'
import { clampInspectorSize } from '../../inspector/prefs'

/** 面板宽度持久化 key（与 Inspector 的 key 分开）。 */
const WIDTH_KEY = 'majortom_files_panel_width'
/** 面板宽度写到的 CSS 变量（与 Inspector 的 `--inspector-size` 分开，互不覆盖）。 */
const SIZE_VAR = '--files-panel-size'

function loadWidth(): number | null {
  try {
    const raw = localStorage.getItem(WIDTH_KEY)
    if (!raw) return null
    const n = Number(raw)
    return Number.isFinite(n) && n > 0 ? Math.round(n) : null
  } catch {
    return null
  }
}

function saveWidth(width: number | null) {
  try {
    if (width === null) localStorage.removeItem(WIDTH_KEY)
    else localStorage.setItem(WIDTH_KEY, String(Math.round(width)))
  } catch {
    /* ignore */
  }
}

/** 文件树宽度持久化 key。 */
const TREE_WIDTH_KEY = 'majortom_files_tree_width'
/** 文件树宽度写到的 CSS 变量。 */
const TREE_VAR = '--files-tree-size'
/** 文件树默认宽度 / 最小宽度 / 详情区最小宽度（px）。 */
const TREE_WIDTH_DEFAULT = 220
const TREE_WIDTH_MIN = 140
const DETAIL_MIN_WIDTH = 220

function loadTreeWidth(): number | null {
  try {
    const raw = localStorage.getItem(TREE_WIDTH_KEY)
    if (!raw) return null
    const n = Number(raw)
    return Number.isFinite(n) && n > 0 ? Math.round(n) : null
  } catch {
    return null
  }
}

function saveTreeWidth(width: number | null) {
  try {
    if (width === null) localStorage.removeItem(TREE_WIDTH_KEY)
    else localStorage.setItem(TREE_WIDTH_KEY, String(Math.round(width)))
  } catch {
    /* ignore */
  }
}

/** 文件树宽度的上下界：由面板自身宽度决定，保证详情区不被挤没。 */
function treeWidthBounds(panelWidth: number): { min: number; max: number } {
  const width = Number.isFinite(panelWidth) && panelWidth > 0 ? panelWidth : 520
  const max = Math.max(TREE_WIDTH_MIN, width - DETAIL_MIN_WIDTH - 6)
  return { min: Math.min(TREE_WIDTH_MIN, max), max }
}

interface TreeState {
  /** 已展开的目录（相对 root 的路径）。 */
  open: Set<string>
  /** 目录路径 → 条目列表。 */
  entries: Map<string, FileEntry[]>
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

export interface WorkspaceFilesPanelProps {
  /** 文件根 id，默认 `workspace`。 */
  rootId?: string
  /** 当前布局模式（与 Inspector 共用 `.agent-content` 的断点）。 */
  layoutMode: LayoutMode
  /** `.agent-content` 的尺寸（用于把柄 clamp）。 */
  contentWidth: number
  contentHeight: number
  onClose?: () => void
  /** 嵌入模式：只渲染内容，不渲染抽屉外壳 / 标题栏 / 把柄（由右侧面板的 tab 承载）。 */
  embedded?: boolean
}

/** 把已加载的目录树拍平成带缩进的行。 */
function flatten(tree: TreeState, dir: string, depth = 0): { entry: FileEntry; depth: number }[] {
  const list = tree.entries.get(dir)
  if (!list) return []
  const out: { entry: FileEntry; depth: number }[] = []
  for (const entry of list) {
    out.push({ entry, depth })
    if (entry.is_dir && tree.open.has(entry.path)) {
      out.push(...flatten(tree, entry.path, depth + 1))
    }
  }
  return out
}

export function WorkspaceFilesPanel({
  rootId = 'workspace',
  layoutMode,
  contentWidth,
  contentHeight,
  onClose,
  embedded = false,
}: WorkspaceFilesPanelProps) {
  // 尺寸变量写在面板自身，而不是 `.agent-content`：两者共用容器时互不干扰。
  const panelRef = useRef<HTMLElement>(null)
  const [width, setWidth] = useState<number | null>(() => loadWidth())
  const widthRef = useRef(width)
  widthRef.current = width
  const [tree, setTree] = useState<TreeState>({ open: new Set(), entries: new Map() })
  const [active, setActive] = useState('')
  const [file, setFile] = useState<FileContent | null>(null)
  /** 详情区的展示模式：内容 / 与 HEAD 的差异。 */
  const [view, setView] = useState<'content' | 'diff'>('diff')
  const [diff, setDiff] = useState<FileDiff | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  /** 文件树顶部的切换：全部文件 / 已修改文件（参照 dinotty 的 git 变更列表）。 */
  const [treeTab, setTreeTab] = useState<'all' | 'changed'>('all')
  const [changed, setChanged] = useState<ChangedFile[]>([])
  const [changedLoading, setChangedLoading] = useState(false)
  const [changedError, setChangedError] = useState('')
  /** 文件树是否收起（收起后详情区占满整个面板）。 */
  const [treeCollapsed, setTreeCollapsed] = useState(false)
  /** 文件树宽度（px）；null 表示用 CSS 默认值。 */
  const [treeWidth, setTreeWidth] = useState<number | null>(() => loadTreeWidth())
  /** 面板自身宽度（用于 clamp 文件树宽度）。 */
  const [panelWidth, setPanelWidth] = useState(0)
  const bodyRef = useRef<HTMLDivElement>(null)

  const loadDir = useCallback(
    async (dir: string) => {
      try {
        const listing = await fetchFileList(rootId, dir)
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
    },
    [rootId],
  )

  // 首次挂载加载顶层目录。
  useEffect(() => {
    setTree({ open: new Set(), entries: new Map() })
    setActive('')
    setFile(null)
    setDiff(null)
    setView('diff')
    void loadDir('')
  }, [loadDir])

  const toggleDir = (entry: FileEntry) => {
    if (tree.open.has(entry.path)) {
      setTree((prev) => {
        const open = new Set(prev.open)
        open.delete(entry.path)
        return { ...prev, open }
      })
      return
    }
    void loadDir(entry.path)
  }

  const openFile = async (entry: FileEntry) => {
    setActive(entry.path)
    setView('content')
    setDiff(null)
    setLoading(true)
    try {
      const c = await fetchFileContent(rootId, entry.path)
      setFile(c)
      setError('')
    } catch (e) {
      setFile(null)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }

  /** 切换到差异视图：按需拉取 HEAD 与工作区两份内容。 */
  const openDiff = async (path: string) => {
    setView('diff')
    setLoading(true)
    try {
      setDiff(await fetchFileDiff(rootId, path))
      setError('')
    } catch (e) {
      setDiff(null)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }

  /** 拉取已修改文件列表（git 变更）。 */
  const loadChanged = useCallback(async () => {
    setChangedLoading(true)
    try {
      const res = await fetchFileChanges(rootId)
      setChanged(res.files ?? [])
      setChangedError('')
    } catch (e) {
      setChanged([])
      setChangedError(e instanceof Error ? e.message : String(e))
    } finally {
      setChangedLoading(false)
    }
  }, [rootId])

  // 切到「已修改」时按需拉取。
  useEffect(() => {
    if (treeTab === 'changed') void loadChanged()
  }, [treeTab, loadChanged])

  /** 打开一个已修改文件：直接进差异视图。 */
  const openChanged = async (f: ChangedFile) => {
    setActive(f.path)
    try {
      const c = await fetchFileContent(rootId, f.path)
      setFile(c)
      setError('')
    } catch {
      // 删除的文件读不到内容，差异视图仍可用
      setFile({ root: rootId, path: f.path, name: f.name, content: '', size: 0 })
    }
    await openDiff(f.path)
  }

  /** 重新拉取已展开目录，保留当前选中文件。 */
  const refresh = async () => {
    setRefreshing(true)
    try {
      const dirs = ['', ...Array.from(tree.open)]
      for (const dir of dirs) {
        await loadDir(dir)
      }
      if (treeTab === 'changed') await loadChanged()
      if (active) {
        const c = await fetchFileContent(rootId, active)
        setFile(c)
        if (view === 'diff') setDiff(await fetchFileDiff(rootId, active))
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setRefreshing(false)
    }
  }

  const rows = useMemo(() => flatten(tree, ''), [tree])

  const size = clampInspectorSize(width, contentWidth)
  const canResize = resizerEnabled(layoutMode)

  // 把当前宽度写到面板自身的 CSS 变量（拖拽期间由 Resizer 直接写，避免 React 重算）。
  useEffect(() => {
    const el = panelRef.current
    if (!el) return
    if (width === null) {
      el.style.removeProperty(SIZE_VAR)
      return
    }
    el.style.setProperty(SIZE_VAR, `${size}px`)
  }, [width, size])

  // 观测面板宽度（嵌入模式下没有 panelRef，量 body 容器即可），用于 clamp 文件树宽度。
  useEffect(() => {
    const el = panelRef.current ?? bodyRef.current
    if (!el) return
    const measure = () => setPanelWidth(el.clientWidth)
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [embedded])

  // 文件树宽度写到 body 容器的 CSS 变量。
  useEffect(() => {
    const el = bodyRef.current
    if (!el) return
    if (treeWidth === null) {
      el.style.removeProperty(TREE_VAR)
      return
    }
    const { min, max } = treeWidthBounds(panelWidth)
    el.style.setProperty(TREE_VAR, `${Math.round(Math.min(max, Math.max(min, treeWidth)))}px`)
  }, [treeWidth, panelWidth])

  const treeBounds = treeWidthBounds(panelWidth)
  const treeSize = Math.round(
    Math.min(treeBounds.max, Math.max(treeBounds.min, treeWidth ?? TREE_WIDTH_DEFAULT)),
  )

  const onResize = useCallback((next: number, commit: boolean) => {
    const clamped = clampInspectorSize(next, contentWidth)
    if (commit) {
      setWidth(clamped)
      saveWidth(clamped)
      return
    }
    // 拖拽中只更新本地状态，不持久化
    setWidth(clamped)
  }, [contentWidth])

  const onResetWidth = useCallback(() => {
    const el = panelRef.current
    if (el) el.style.removeProperty(SIZE_VAR)
    setWidth(null)
    saveWidth(null)
  }, [])

  const body = (
    <div ref={bodyRef} className={`files-panel-body${treeCollapsed ? ' tree-collapsed' : ''}`}>
      <div className="files-panel-list" role="tree" aria-label={t('文件列表')}>
        <div className="files-panel-list-head">
          <div className="preview-tabs files-panel-tabs" role="tablist" aria-label={t('文件视图')}>
            <button
              type="button"
              role="tab"
              className={`preview-tab${treeTab === 'all' ? ' active' : ''}`}
              aria-selected={treeTab === 'all'}
              title={t('文件')}
              aria-label={t('文件')}
              onClick={() => setTreeTab('all')}
            >
              <FolderTree size={14} />
            </button>
            <button
              type="button"
              role="tab"
              className={`preview-tab${treeTab === 'changed' ? ' active' : ''}`}
              aria-selected={treeTab === 'changed'}
              title={t('已修改')}
              aria-label={t('已修改')}
              onClick={() => setTreeTab('changed')}
            >
              <GitCompare size={14} />
            </button>
          </div>
          <span className="spacer" />
          <button
            type="button"
            className="icon-btn sm"
            title={t('收起文件树')}
            aria-label={t('收起文件树')}
            aria-expanded={!treeCollapsed}
            onClick={() => setTreeCollapsed(true)}
          >
            <PanelLeftClose />
          </button>
        </div>
        {treeTab === 'all' && rows.length === 0 && <div className="field-hint">{t('（空目录）')}</div>}
        {treeTab === 'all' &&
          rows.map((row) => (
            <button
              key={row.entry.path}
              type="button"
              role="treeitem"
              aria-selected={row.entry.path === active}
              className={`skill-file-row${row.entry.path === active ? ' active' : ''}`}
              style={{ paddingLeft: 6 + row.depth * 12 }}
              title={row.entry.path}
              onClick={() => (row.entry.is_dir ? toggleDir(row.entry) : void openFile(row.entry))}
            >
              {row.entry.is_dir ? (
                <>
                  {tree.open.has(row.entry.path) ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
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
        {treeTab === 'changed' && (
          <div className="files-changed-list" role="list" aria-label={t('已修改文件')}>
            {changedLoading && <div className="field-hint">{t('加载中…')}</div>}
            {!changedLoading && changedError && <div className="field-hint">{changedError}</div>}
            {!changedLoading && !changedError && changed.length === 0 && (
              <div className="field-hint">{t('没有已修改的文件')}</div>
            )}
            {!changedLoading &&
              changed.map((f) => (
                <button
                  key={f.path}
                  type="button"
                  role="listitem"
                  className={`skill-file-row${f.path === active ? ' active' : ''}`}
                  title={f.path}
                  onClick={() => void openChanged(f)}
                >
                  <span className={`files-changed-status files-changed-status-${f.status}`} title={f.status}>
                    {f.status === 'A' ? <FilePlus size={13} /> : f.status === 'D' ? <FileMinus size={13} /> : f.status === 'R' ? <FileSymlink size={13} /> : <FilePen size={13} />}
                  </span>
                  <span className="skill-file-label">{f.name}</span>
                </button>
              ))}
          </div>
        )}
      </div>

      {!treeCollapsed && (
        <InspectorResizer
          size={treeSize}
          contentWidth={panelWidth}
          contentHeight={contentHeight}
          bounds={treeBounds}
          anchor="right"
          cssVar={TREE_VAR}
          targetRef={bodyRef}
          label="拖拽调整文件树宽度"
          onResize={(next, commit) => {
            setTreeWidth(next)
            if (commit) saveTreeWidth(next)
          }}
          onReset={() => {
            const el = bodyRef.current
            if (el) el.style.removeProperty(TREE_VAR)
            setTreeWidth(null)
            saveTreeWidth(null)
          }}
        />
      )}

      <div className="files-panel-detail">
        {treeCollapsed && (
          <div className="files-detail-head files-detail-head-collapsed">
            <button
              type="button"
              className="icon-btn sm"
              title={t('展开文件树')}
              aria-label={t('展开文件树')}
              aria-expanded={false}
              onClick={() => setTreeCollapsed(false)}
            >
              <PanelLeftOpen />
            </button>
            <span className="files-detail-collapsed-label">{t('文件树已收起')}</span>
          </div>
        )}
        {error && <div className="md-body file-preview-error">{error}</div>}
        {!error && loading && <div className="md-body">{t('加载中…')}</div>}
        {!error && !loading && file && (
          <>
            <div className="files-detail-head">
              <FileIcon path={file.name} size={13} />
              <strong>{file.name}</strong>
              <span>{formatSize(file.size)}</span>
              <div className="preview-tabs">
                <button
                  type="button"
                  className={`preview-tab${view === 'content' ? ' active' : ''}`}
                  aria-pressed={view === 'content'}
                  title={t('内容')}
                  aria-label={t('内容')}
                  onClick={() => setView('content')}
                >
                  <FileText size={14} />
                </button>
                <button
                  type="button"
                  className={`preview-tab${view === 'diff' ? ' active' : ''}`}
                  aria-pressed={view === 'diff'}
                  title={t('差异')}
                  aria-label={t('差异')}
                  onClick={() => void openDiff(file.path)}
                >
                  <GitCompare size={14} />
                </button>
              </div>
            </div>
            {view === 'diff' ? (
              diff ? (
                <FileDiffView diff={diff} className="files-detail-body" />
              ) : null
            ) : (
              <FilePreview
                content={file.content}
                name={file.name}
                rawUrl={rawFileUrl(rootId, file.path)}
                baseHref={rawBaseHref(rootId, file.path)}
                className="files-detail-body"
              />
            )}
          </>
        )}
        {!error && !loading && !file && (
          <div className="md-body file-preview-empty">{t('从左侧选择一个文件查看详情')}</div>
        )}
      </div>
    </div>
  )

  // 嵌入模式：由右侧面板（InspectorPanel）的 tab 提供外壳与标题栏。
  if (embedded) return body

  return (
    <>
      {canResize && (
        <InspectorResizer
          size={size}
          contentWidth={contentWidth}
          contentHeight={contentHeight}
          onResize={onResize}
          onReset={onResetWidth}
          targetRef={panelRef}
          cssVar={SIZE_VAR}
          label="拖拽调整文件面板宽度"
        />
      )}
    <aside ref={panelRef} className="inspector files-panel" aria-label={t('工作区文件')}>
      <div className="insp-head">
        <div className="insp-head-row">
          <span className="insp-title">
            <FolderTree aria-hidden="true" />
            {t('工作区文件')}
          </span>
          <span className="spacer" />
          <button
            type="button"
            className="icon-btn sm"
            title={t('刷新')}
            aria-label={t('刷新')}
            disabled={refreshing}
            onClick={() => void refresh()}
          >
            <RefreshCw />
          </button>
          <button
            type="button"
            className="icon-btn sm"
            title={t('关闭文件面板')}
            aria-label={t('关闭文件面板')}
            onClick={onClose}
          >
            <X />
          </button>
        </div>
      </div>

      {body}
    </aside>
    </>
  )
}
