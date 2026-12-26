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
import { ChevronDown, ChevronRight, FolderTree, RefreshCw, X } from 'lucide-react'
import { fetchFileContent, fetchFileList } from '../../api'
import type { FileContent, FileEntry } from '../../types'
import { t } from '../../i18n'
import { FileIcon, FolderIcon } from '../FileIcon'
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
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [refreshing, setRefreshing] = useState(false)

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

  /** 重新拉取已展开目录，保留当前选中文件。 */
  const refresh = async () => {
    setRefreshing(true)
    try {
      const dirs = ['', ...Array.from(tree.open)]
      for (const dir of dirs) {
        await loadDir(dir)
      }
      if (active) {
        const c = await fetchFileContent(rootId, active)
        setFile(c)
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
    <div className="files-panel-body">
      <div className="files-panel-list" role="tree" aria-label={t('文件列表')}>
        {rows.length === 0 && <div className="field-hint">{t('（空目录）')}</div>}
        {rows.map((row) => (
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
      </div>

      <div className="files-panel-detail">
        {error && <div className="md-body file-preview-error">{error}</div>}
        {!error && loading && <div className="md-body">{t('加载中…')}</div>}
        {!error && !loading && file && (
          <>
            <div className="files-detail-head">
              <FileIcon path={file.name} size={13} />
              <strong>{file.name}</strong>
              <span>{formatSize(file.size)}</span>
            </div>
            <FilePreview
              content={file.content}
              name={file.name}
              rawUrl={rawFileUrl(rootId, file.path)}
              className="files-detail-body"
            />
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
