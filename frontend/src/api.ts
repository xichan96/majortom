import type {
  RawMsg, RoleDraft, SessionMeta, SettingsSaveResponse, SettingsSnapshot,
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
  if (!r.ok) throw new Error(`加载会话失败 (${r.status})`)
  const j = await r.json()
  return sortSessionsByUpdated(((j.sessions || []) as SessionMeta[]).map(normSession))
}

export async function createSession(): Promise<string> {
  const r = await fetch('/api/sessions', { method: 'POST' })
  if (!r.ok) throw new Error(`创建会话失败 (${r.status})`)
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
  const j = await jsonOrThrow<Partial<SessionTrace>>(r, '加载调用轨迹失败')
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
  await jsonOrThrow<{ deleted?: string }>(r, '删除会话失败')
}

/** 重命名会话：空标题清空自定义名称，列表回退到派生预览。返回服务端规范化后的标题。 */
export async function renameSession(id: string, title: string): Promise<string> {
  const r = await fetch('/api/sessions/' + encodeURIComponent(id), {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title }),
  })
  const j = await jsonOrThrow<{ title?: string }>(r, '重命名会话失败')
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
  return jsonOrThrow<SettingsSnapshot>(r, '加载设置失败')
}

export async function saveSettings(patch: Record<string, unknown>): Promise<SettingsSaveResponse> {
  const r = await fetch('/api/settings', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch),
  })
  return jsonOrThrow<SettingsSaveResponse>(r, '保存设置失败')
}

export interface ConnectionTest { ok: boolean; models: number; message: string }

export async function testConnection(draft: { provider: string; base_url: string; api_key: string; model: string }): Promise<ConnectionTest> {
  const r = await fetch('/api/settings/test', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(draft),
  })
  return jsonOrThrow<ConnectionTest>(r, '测试连接失败')
}

export async function saveRole(draft: RoleDraft): Promise<{ path: string; snapshot: SettingsSnapshot }> {
  const r = await fetch('/api/settings/roles', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(draft),
  })
  return jsonOrThrow<{ path: string; snapshot: SettingsSnapshot }>(r, '保存角色失败')
}

export async function deleteRole(name: string): Promise<{ snapshot: SettingsSnapshot }> {
  const r = await fetch('/api/settings/roles/' + encodeURIComponent(name), { method: 'DELETE' })
  return jsonOrThrow<{ snapshot: SettingsSnapshot }>(r, '删除角色失败')
}
