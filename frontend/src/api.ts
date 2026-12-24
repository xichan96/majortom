import type { RawMsg, SessionMeta } from './types'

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
