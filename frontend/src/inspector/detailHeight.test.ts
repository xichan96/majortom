import { describe, expect, it } from 'vitest'
import {
  DETAIL_HEIGHT_DEFAULT,
  DETAIL_HEIGHT_KEY,
  DETAIL_HEIGHT_MIN,
  DETAIL_LIST_MIN,
  DETAIL_RESIZER_SIZE,
  clampDetailHeight,
  detailHeightBounds,
  loadDetailHeight,
  parseDetailHeight,
  saveDetailHeight,
} from './detailHeight'

function memoryStorage(): Storage & { map: Map<string, string> } {
  const map = new Map<string, string>()
  return {
    map,
    get length() {
      return map.size
    },
    clear: () => map.clear(),
    getItem: (k: string) => (map.has(k) ? (map.get(k) as string) : null),
    key: (i: number) => [...map.keys()][i] ?? null,
    removeItem: (k: string) => void map.delete(k),
    setItem: (k: string, v: string) => void map.set(k, v),
  }
}

describe('detailHeightBounds', () => {
  it('reserves room for the list and the resizer', () => {
    expect(detailHeightBounds(800)).toEqual({
      min: DETAIL_HEIGHT_MIN,
      max: 800 - DETAIL_LIST_MIN - DETAIL_RESIZER_SIZE,
    })
  })

  it('falls back to the default height when the container is unknown', () => {
    const { min, max } = detailHeightBounds(0)
    expect(min).toBe(DETAIL_HEIGHT_MIN)
    expect(max).toBeGreaterThanOrEqual(min)
  })

  it('never returns an inverted range for tiny containers', () => {
    const { min, max } = detailHeightBounds(60)
    expect(max).toBeGreaterThanOrEqual(min)
  })
})

describe('clampDetailHeight', () => {
  it('defaults to the CSS default when unset', () => {
    expect(clampDetailHeight(null, 800)).toBe(DETAIL_HEIGHT_DEFAULT)
    expect(clampDetailHeight(undefined, 800)).toBe(DETAIL_HEIGHT_DEFAULT)
  })

  it('clamps to the container bounds', () => {
    expect(clampDetailHeight(10, 800)).toBe(DETAIL_HEIGHT_MIN)
    expect(clampDetailHeight(5000, 800)).toBe(800 - DETAIL_LIST_MIN - DETAIL_RESIZER_SIZE)
  })

  it('rounds and tolerates non-finite input', () => {
    expect(clampDetailHeight(300.6, 800)).toBe(301)
    expect(clampDetailHeight(Number.NaN, 800)).toBe(DETAIL_HEIGHT_MIN)
  })
})

describe('parseDetailHeight', () => {
  it('parses positive numbers and rejects everything else', () => {
    expect(parseDetailHeight('320')).toBe(320)
    expect(parseDetailHeight(' 320.4 ')).toBe(320)
    expect(parseDetailHeight('')).toBeNull()
    expect(parseDetailHeight(null)).toBeNull()
    expect(parseDetailHeight('abc')).toBeNull()
    expect(parseDetailHeight('-5')).toBeNull()
    expect(parseDetailHeight('0')).toBeNull()
  })
})

describe('loadDetailHeight / saveDetailHeight', () => {
  it('round-trips through storage', () => {
    const store = memoryStorage()
    expect(loadDetailHeight(store)).toBeNull()
    saveDetailHeight(340, store)
    expect(store.getItem(DETAIL_HEIGHT_KEY)).toBe('340')
    expect(loadDetailHeight(store)).toBe(340)
  })

  it('clears the key when reset to the default', () => {
    const store = memoryStorage()
    saveDetailHeight(340, store)
    saveDetailHeight(null, store)
    expect(store.getItem(DETAIL_HEIGHT_KEY)).toBeNull()
    expect(loadDetailHeight(store)).toBeNull()
  })

  it('survives a throwing storage', () => {
    const broken = {
      getItem: () => {
        throw new Error('nope')
      },
      setItem: () => {
        throw new Error('nope')
      },
      removeItem: () => {
        throw new Error('nope')
      },
    } as unknown as Storage
    expect(loadDetailHeight(broken)).toBeNull()
    expect(() => saveDetailHeight(300, broken)).not.toThrow()
    expect(() => saveDetailHeight(null, broken)).not.toThrow()
  })
})
