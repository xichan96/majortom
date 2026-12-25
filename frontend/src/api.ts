import type {
  RawMsg, RoleDraft, SessionMeta, SettingsSaveResponse, SettingsSnapshot,
} from './types'

function normSession(s: SessionMeta): SessionMeta {
  return { ID: s.ID || s.id || '', Updated: s.Updated || s.updated || '', Turns: s.Turns ?? s.turns ?? 0, Preview: s.Preview || s.preview || '' }
}

export async function fetchSessions(): Promise<SessionMeta[]> {
  const r = await fetch('/api/sessions')
  if (!r.ok) throw new Error(`加载会话失败 (${r.status})`)
  const j = await r.json()
  return ((j.sessions || []) as SessionMeta[]).map(normSession)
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
