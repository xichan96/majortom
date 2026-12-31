import { afterEach, describe, expect, it, vi } from 'vitest'
import { createSession, deleteSession, fetchHistory, fetchSessions, fetchSessionTraces, renameSession, searchSessions, sortSessionsByUpdated } from './api'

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
      { ID: 'a', Updated: 't1', Turns: 2, Preview: 'hi', Title: '' },
      { ID: 'b', Updated: 't2', Turns: 3, Preview: 'yo', Title: '' },
    ])
  })

  it('normalises the renamed title field in both casings', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        jsonResponse({
          sessions: [
            { ID: 'a', Updated: 't1', Turns: 2, Preview: 'hi', Title: '巡检' },
            { id: 'b', updated: 't2', turns: 3, preview: 'yo', title: '部署' },
          ],
        }),
      ),
    )

    const got = await fetchSessions()
    expect(got.map((s) => s.Title)).toEqual(['巡检', '部署'])
  })

  it('sorts sessions by updated time, newest first', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        jsonResponse({
          sessions: [
            { ID: 'old', Updated: '2026-12-24T10:00:00Z', Preview: 'old' },
            { ID: 'newest', Updated: '2026-12-25T12:00:00Z', Preview: 'newest' },
            { ID: 'middle', Updated: '2026-12-25T08:00:00Z', Preview: 'middle' },
            { ID: 'missing', Updated: '', Preview: 'missing' },
          ],
        }),
      ),
    )

    const got = await fetchSessions()
    expect(got.map((s) => s.ID)).toEqual(['newest', 'middle', 'old', 'missing'])
  })

  it('throws with the status when the server rejects', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('', { status: 500 })))
    await expect(fetchSessions()).rejects.toThrow('500')
  })
})

describe('sortSessionsByUpdated', () => {
  it('keeps relative order for equal or invalid timestamps', () => {
    const list = [
      { ID: 'a', Updated: '', Preview: 'a' },
      { ID: 'b', Updated: 'not-a-date', Preview: 'b' },
      { ID: 'c', Updated: '2026-12-24T10:00:00Z', Preview: 'c' },
      { ID: 'd', Updated: '2026-12-24T10:00:00Z', Preview: 'd' },
    ]
    expect(sortSessionsByUpdated(list).map((s) => s.ID)).toEqual(['c', 'd', 'a', 'b'])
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
describe('deleteSession', () => {
  it('sends DELETE to the url-escaped session path', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ deleted: 'a/b c' }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(deleteSession('a/b c')).resolves.toBeUndefined()
    expect(fetchMock.mock.calls[0]).toEqual(['/api/sessions/a%2Fb%20c', { method: 'DELETE' }])
  })

  it('surfaces the server error message', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ error: 'session not found: x' }, 404)))
    await expect(deleteSession('x')).rejects.toThrow('session not found: x')
  })
})

describe('renameSession', () => {
  it('sends PATCH with the title and returns the normalised name', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ id: 'a/b', title: '巡检 web-01' }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(renameSession('a/b', '  巡检 web-01 ')).resolves.toBe('巡检 web-01')
    expect(fetchMock.mock.calls[0]).toEqual([
      '/api/sessions/a%2Fb',
      { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ title: '  巡检 web-01 ' }) },
    ])
  })

  it('returns an empty string when the title is cleared', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ id: 'a', title: '' })))
    await expect(renameSession('a', '')).resolves.toBe('')
  })

  it('surfaces the server error message', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ error: 'session not found: x' }, 404)))
    await expect(renameSession('x', '新名字')).rejects.toThrow('session not found: x')
  })
})

describe('fetchSessionTraces', () => {
  const traceBody = {
    session_id: 's-1',
    capture_enabled: true,
    available: true,
    scan_truncated: false,
    turns: [
      {
        turn_id: '8f4c2a1b9d3e4f60a1b2c3d4e5f60718',
        turn: 3,
        started_at_us: 1766660000000000,
        ended_at_us: 1766660030700000,
        status: 'ok',
        complete: true,
        ongoing: false,
        summary: { wall_us: 30700000, llm_us: 17000000, tool_exec_us: 4750000, tool_max_concurrent: 2, approval_us: 1400000, mcp_us: 1870000 },
        spans: [
          { schema: 2, ts_us: 1766660000000000, kind: 'llm', turn_id: '8f4c2a1b9d3e4f60a1b2c3d4e5f60718', dur_us: 3800000, first_us: 620000, status: 'ok', attrs: { iteration: 1 } },
        ],
      },
    ],
  }

  it('requests the traces endpoint with the limit and returns the payload', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(traceBody))
    vi.stubGlobal('fetch', fetchMock)

    const got = await fetchSessionTraces('s-1')
    expect(fetchMock.mock.calls[0][0]).toBe('/api/sessions/s-1/traces?limit=10')
    expect(got).toEqual(traceBody)
  })

  it('encodes the session id and honours a custom limit', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(traceBody))
    vi.stubGlobal('fetch', fetchMock)

    await fetchSessionTraces('a/b c', 3)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/sessions/a%2Fb%20c/traces?limit=3')
  })

  it('keeps capture_enabled=false with historical turns available', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(jsonResponse({ ...traceBody, capture_enabled: false, available: true })),
    )
    const got = await fetchSessionTraces('s-1')
    expect(got.capture_enabled).toBe(false)
    expect(got.available).toBe(true)
    expect(got.turns).toHaveLength(1)
  })

  it('normalises a missing turns array to empty', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ session_id: 's-1' })))
    const got = await fetchSessionTraces('s-1')
    expect(got).toEqual({
      session_id: 's-1',
      capture_enabled: false,
      available: false,
      scan_truncated: false,
      turns: [],
    })
  })

  it('surfaces the server error message on 404', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ error: 'session not found: x' }, 404)))
    await expect(fetchSessionTraces('x')).rejects.toThrow('session not found: x')
  })
})

describe('searchSessions', () => {
  it('sends the query, limit and field filter to the search endpoint', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ query: 'needle', fields: ['prompt'], hits: [], total: 0, complete: true }))
    vi.stubGlobal('fetch', fetchMock)

    await searchSessions('  needle  ', ['prompt'], 10)
    const url = String(fetchMock.mock.calls[0][0])
    expect(url).toContain('/api/sessions/search?')
    expect(url).toContain('q=needle')
    expect(url).toContain('limit=10')
    expect(url).toContain('fields=prompt')
    // No workspace scope unless asked for: the whole session list is searched by default.
    expect(url).not.toContain('workspace=')
  })

  it('passes the workspace scope through when given', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ query: 'needle', hits: [], total: 0, complete: true }))
    vi.stubGlobal('fetch', fetchMock)

    await searchSessions('needle', undefined, 30, 'current')
    expect(String(fetchMock.mock.calls[0][0])).toContain('workspace=current')
  })

  it('short-circuits a blank query without hitting the server', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)

    const got = await searchSessions('   ')
    expect(fetchMock).not.toHaveBeenCalled()
    expect(got).toEqual({ query: '', fields: [], hits: [], total: 0, complete: true })
  })

  it('reports an incomplete result as incomplete', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(jsonResponse({ query: 'needle', hits: [{ session_id: 's1', field: 'prompt' }], total: 1, complete: false })),
    )
    const got = await searchSessions('needle')
    expect(got.complete).toBe(false)
    expect(got.total).toBe(1)
  })
})
