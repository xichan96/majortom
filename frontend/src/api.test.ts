import { afterEach, describe, expect, it, vi } from 'vitest'
import { createSession, fetchHistory, fetchSessions } from './api'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('fetchSessions', () => {
  it('normalises unexported and exported field casings', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      jsonResponse({
        sessions: [
          { ID: 'a', Updated: 't1', Turns: 2, Preview: 'hi' },
          { id: 'b', updated: 't2', turns: 3, preview: 'yo' },
        ],
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    const got = await fetchSessions()
    expect(fetchMock.mock.calls[0][0]).toBe('/api/sessions')
    expect(got).toEqual([
      { ID: 'a', Updated: 't1', Turns: 2, Preview: 'hi' },
      { ID: 'b', Updated: 't2', Turns: 3, Preview: 'yo' },
    ])
  })

  it('throws with the status when the server rejects', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('', { status: 500 })))
    await expect(fetchSessions()).rejects.toThrow('500')
  })
})

describe('createSession', () => {
  it('posts to /api/sessions and returns the id', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ id: 's-1' }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(createSession()).resolves.toBe('s-1')
    expect(fetchMock.mock.calls[0]).toEqual(['/api/sessions', { method: 'POST' }])
  })
})

describe('fetchHistory', () => {
  it('url-escapes the session id and accepts both message casings', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ Messages: [{ Role: 'user', Content: 'x' }] }))
    vi.stubGlobal('fetch', fetchMock)

    const got = await fetchHistory('a/b c')
    expect(fetchMock.mock.calls[0][0]).toBe('/api/sessions/a%2Fb%20c')
    expect(got.messages).toEqual([{ Role: 'user', Content: 'x' }])
  })

  it('treats a missing session as empty history instead of failing', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('', { status: 404 })))
    await expect(fetchHistory('nope')).resolves.toEqual({ messages: [] })
  })
})