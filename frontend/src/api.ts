import { t } from './i18n'
import type {
  FileChanges, FileContent, FileDiff, FileListing, FileRoot, RawMsg, RoleDraft, SearchHit, SearchResult, SessionMeta, SettingsSaveResponse, SettingsSnapshot,
} from './types'
import type { SessionTrace } from './inspector/types'

function normSession(s: SessionMeta): SessionMeta {
  return {
    ID: s.ID || s.id || '', Updated: s.Updated || s.updated || '', Turns: s.Turns ?? s.turns ?? 0,
    Preview: s.Preview || s.preview || '', Title: s.Title || s.title || '',
  }
}

/** 解析会话更新时间；无法解析（缺失/非法）排到最后。 */
function updatedTime(s: SessionMeta): number {
  const raw = (s.Updated || s.updated || '').trim()
  if (!raw) return Number.NEGATIVE_INFINITY
  const ms = Date.parse(raw)
  return Number.isNaN(ms) ? Number.NEGATIVE_INFINITY : ms
}

/** 会话列表按更新时间倒序：最近更新的排最上面；时间相同或缺失时保持原有顺序。 */
export function sortSessionsByUpdated(list: SessionMeta[]): SessionMeta[] {
  return [...list].sort((a, b) => {
    const ta = updatedTime(a)
    const tb = updatedTime(b)
    if (ta === tb) return 0
    return tb - ta
  })
}

export async function fetchSessions(): Promise<SessionMeta[]> {
  const r = await fetch('/api/sessions')
  if (!r.ok) throw new Error(`${t('加载会话失败')} (${r.status})`)
  const j = await r.json()
  return sortSessionsByUpdated(((j.sessions || []) as SessionMeta[]).map(normSession))
}

/**
 * 会话全文检索（`GET /api/sessions/search`）。
 *
 * 空查询返回空结果，不请求服务端；命中带 snippet 与 UTF-16 高亮区间，
 * 由侧边栏直接切片渲染（docs/designs/harness-borrowing.md §3.2 P1）。
 *
 * `workspace` 传 `'current'` 时服务端按它当前的 working directory 过滤，
 * 只搜同一个项目下的会话（§3.2 P2 workspace scope）。
 */
export async function searchSessions(query: string, fields?: string[], limit = 30, workspace?: string): Promise<SearchResult> {
  const q = query.trim()
  if (!q) return { query: '', fields: fields || [], hits: [], total: 0, complete: true }
  const params = new URLSearchParams({ q, limit: String(limit) })
  if (fields && fields.length) params.set('fields', fields.join(','))
  if (workspace) params.set('workspace', workspace)
  const r = await fetch('/api/sessions/search?' + params.toString())
  if (!r.ok) throw new Error(`${t('搜索会话失败')} (${r.status})`)
  const j = await r.json()
  return {
    query: j.query || q,
    fields: j.fields || [],
    hits: (j.hits || []) as SearchHit[],
    total: j.total ?? (j.hits || []).length,
    complete: j.complete !== false,
  }
}

export async function createSession(): Promise<string> {
  const r = await fetch('/api/sessions', { method: 'POST' })
  if (!r.ok) throw new Error(`${t('创建会话失败')} (${r.status})`)
  const j = await r.json()
  return j.id
}

export async function fetchHistory(id: string): Promise<{ messages: RawMsg[] }> {
  const r = await fetch('/api/sessions/' + encodeURIComponent(id))
  if (!r.ok) return { messages: [] }
  const j = await r.json()
  return { messages: (j.messages || j.Messages || []) as RawMsg[] }
}

/**
 * 拉取会话最近若干回合的 trace（`GET /api/sessions/:id/traces?limit=N`）。
 *
 * 响应契约见 docs/internals/inspector.md §4.2：`capture_enabled` 与 `available`
 * 分开返回——关闭采集但存在历史数据时仍返回 `turns`。
 */
export async function fetchSessionTraces(id: string, limit = 10): Promise<SessionTrace> {
  const r = await fetch(
    `/api/sessions/${encodeURIComponent(id)}/traces?limit=${encodeURIComponent(String(limit))}`,
  )
  const j = await jsonOrThrow<Partial<SessionTrace>>(r, t('加载调用轨迹失败'))
  return {
    session_id: j?.session_id || id,
    capture_enabled: Boolean(j?.capture_enabled),
    available: Boolean(j?.available),
    scan_truncated: Boolean(j?.scan_truncated),
    turns: Array.isArray(j?.turns) ? j.turns : [],
  }
}

/** 删除一条会话记录（持久化历史与 Markdown 日志）。 */export async function deleteSession(id: string): Promise<void> {
  const r = await fetch('/api/sessions/' + encodeURIComponent(id), { method: 'DELETE' })
  await jsonOrThrow<{ deleted?: string }>(r, t('删除会话失败'))
}

/** 重命名会话：空标题清空自定义名称，列表回退到派生预览。返回服务端规范化后的标题。 */
export async function renameSession(id: string, title: string): Promise<string> {
  const r = await fetch('/api/sessions/' + encodeURIComponent(id), {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title }),
  })
  const j = await jsonOrThrow<{ title?: string }>(r, t('重命名会话失败'))
  return j?.title || ''
}

/** 重新生成会话标题（`POST /api/sessions/:id/title/refresh`）；force 时覆盖用户 pin。 */
export async function refreshSessionTitle(id: string, force = false): Promise<string> {
  const q = force ? '?force=1' : ''
  const r = await fetch('/api/sessions/' + encodeURIComponent(id) + '/title/refresh' + q, { method: 'POST' })
  const j = await jsonOrThrow<{ title?: string }>(r, t('刷新会话标题失败'))
  return j?.title || ''
}

async function jsonOrThrow<T>(r: Response, fallback: string): Promise<T> {
  const raw = await r.text()
  let parsed: unknown = null
  try { parsed = raw ? JSON.parse(raw) : null } catch { /* non-JSON error body */ }
  if (!r.ok) {
    const msg = parsed && typeof parsed === 'object' && 'error' in parsed ? String((parsed as { error: unknown }).error) : ''
    throw new Error(msg || `${fallback} (${r.status})`)
  }
  return parsed as T
}

export async function fetchSettings(): Promise<SettingsSnapshot> {
  const r = await fetch('/api/settings')
  return jsonOrThrow<SettingsSnapshot>(r, t('加载设置失败'))
}

export async function saveSettings(patch: Record<string, unknown>): Promise<SettingsSaveResponse> {
  const r = await fetch('/api/settings', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch),
  })
  return jsonOrThrow<SettingsSaveResponse>(r, t('保存设置失败'))
}

export interface ConnectionTest { ok: boolean; models: number; message: string }

export async function testConnection(draft: { provider: string; base_url: string; api_key: string; model: string }): Promise<ConnectionTest> {
  const r = await fetch('/api/settings/test', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(draft),
  })
  return jsonOrThrow<ConnectionTest>(r, t('测试连接失败'))
}

export async function saveRole(draft: RoleDraft): Promise<{ path: string; snapshot: SettingsSnapshot }> {
  const r = await fetch('/api/settings/roles', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(draft),
  })
  return jsonOrThrow<{ path: string; snapshot: SettingsSnapshot }>(r, t('保存角色失败'))
}

export async function deleteRole(name: string): Promise<{ snapshot: SettingsSnapshot }> {
  const r = await fetch('/api/settings/roles/' + encodeURIComponent(name), { method: 'DELETE' })
  return jsonOrThrow<{ snapshot: SettingsSnapshot }>(r, t('删除角色失败'))
}

export interface SkillInstallTarget { key: string; path: string; label: string }

/** 可安装上传技能包的目录（用户级 ~/.majortom/skills 与项目级 ./.majortom/skills）。 */
export async function fetchSkillTargets(): Promise<SkillInstallTarget[]> {
  const r = await fetch('/api/settings/skills/targets')
  const j = await jsonOrThrow<{ targets?: SkillInstallTarget[] }>(r, t('加载技能安装目录失败'))
  return j?.targets ?? []
}

/** 上传技能包（zip / tar.gz）并安装到指定目录，返回安装路径与刷新后的快照。 */
export async function uploadSkill(file: File, target: string): Promise<{ path: string; snapshot: SettingsSnapshot }> {
  const form = new FormData()
  form.append('file', file)
  form.append('target', target)
  const r = await fetch('/api/settings/skills/upload', { method: 'POST', body: form })
  return jsonOrThrow<{ path: string; snapshot: SettingsSnapshot }>(r, t('上传技能失败'))
}

// ---------- 文件浏览 ----------

/** 可浏览的根目录列表（majortom home + 当前 workspace）。 */
export async function fetchFileRoots(): Promise<FileRoot[]> {
  const r = await fetch('/api/files/roots')
  const j = await jsonOrThrow<{ roots?: FileRoot[] }>(r, t('加载根目录失败'))
  return j?.roots ?? []
}

/** 列出某个根目录下的一层目录。`dir` 为空表示根目录本身。 */
export async function fetchFileList(root: string, dir = ''): Promise<FileListing> {
  const q = new URLSearchParams({ root, dir })
  const r = await fetch('/api/files/list?' + q.toString())
  return jsonOrThrow<FileListing>(r, t('加载目录失败'))
}

/** 列出任意绝对路径目录（root=abs 伪根），供工作目录选择器逐级浏览。 */
export async function fetchDirList(absDir: string): Promise<FileListing> {
  const q = new URLSearchParams({ root: 'abs', dir: absDir })
  const r = await fetch('/api/files/list?' + q.toString())
  return jsonOrThrow<FileListing>(r, t('加载目录失败'))
}

/** 读取一个文件的内容。 */
export async function fetchFileContent(root: string, path: string): Promise<FileContent> {
  const q = new URLSearchParams({ root, path })
  const r = await fetch('/api/files/read?' + q.toString())
  return jsonOrThrow<FileContent>(r, t('读取文件失败'))
}

/** 列出工作区里相对 HEAD 有改动的文件（供文件树「已修改」页签使用）。 */
export async function fetchFileChanges(root: string): Promise<FileChanges> {
  const q = new URLSearchParams({ root })
  const r = await fetch('/api/files/changes?' + q.toString())
  return jsonOrThrow<FileChanges>(r, t('读取变更文件失败'))
}

/** 读取一个文件的 HEAD 与工作区内容（整文件，不是 unified patch），用于 diff 视图。 */
export async function fetchFileDiff(root: string, path: string): Promise<FileDiff> {
  const q = new URLSearchParams({ root, path })
  const r = await fetch('/api/files/diff?' + q.toString())
  return jsonOrThrow<FileDiff>(r, t('读取文件差异失败'))
}
