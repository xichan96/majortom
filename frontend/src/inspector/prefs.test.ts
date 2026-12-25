import { describe, expect, it } from 'vitest'
import {
  BOTTOM_HEIGHT_DEFAULT,
  BOTTOM_HEIGHT_MIN,
  CHAT_MIN_HEIGHT,
  CHAT_MIN_WIDTH,
  DEFAULT_PREFS,
  PREFS_KEYS,
  RESIZER_SIZE,
  RIGHT_WIDTH_DEFAULT,
  RIGHT_WIDTH_MIN,
  bottomHeightBounds,
  clampInspectorSize,
  loadPrefs,
  parsePrefs,
  resetSize,
  rightWidthBounds,
  savePrefs,
  serializePrefs,
  sizeOf,
  withSize,
} from './prefs'

describe('clampInspectorSize', () => {
  it('clamps right width between min and container - chat min - resizer', () => {
    expect(clampInspectorSize(100, 1400)).toBe(RIGHT_WIDTH_MIN)
    expect(clampInspectorSize(9999, 1400)).toBe(1400 - CHAT_MIN_WIDTH - RESIZER_SIZE)
    expect(clampInspectorSize(600, 1400)).toBe(600)
  })

  it('falls back to the default width when unset', () => {
    expect(clampInspectorSize(null, 1400)).toBe(RIGHT_WIDTH_DEFAULT)
  })

  it('never exceeds the container when the container is tiny', () => {
    const { min, max } = rightWidthBounds(500)
    expect(max).toBeGreaterThanOrEqual(min)
    expect(clampInspectorSize(9999, 500)).toBe(max)
  })

  it('clamps bottom height with its own bounds', () => {
    expect(clampInspectorSize(10, 0, 'bottom', 800)).toBe(BOTTOM_HEIGHT_MIN)
    expect(clampInspectorSize(9999, 0, 'bottom', 800)).toBe(800 - CHAT_MIN_HEIGHT - RESIZER_SIZE)
    expect(clampInspectorSize(null, 0, 'bottom', 800)).toBe(BOTTOM_HEIGHT_DEFAULT)
  })

  it('bottom bounds never invert on short containers', () => {
    const { min, max } = bottomHeightBounds(220)
    expect(max).toBeGreaterThanOrEqual(min)
  })
})

describe('parsePrefs / serializePrefs', () => {
  it('parses stored values', () => {
    expect(
      parsePrefs({ open: '1', dock: 'bottom', rightWidth: '640', bottomHeight: '320' }),
    ).toEqual({ open: true, dock: 'bottom', rightWidth: 640, bottomHeight: 320 })
  })

  it('tolerates missing and malformed values', () => {
    expect(parsePrefs({})).toEqual(DEFAULT_PREFS)
    expect(DEFAULT_PREFS.dock).toBe('bottom')
    expect(parsePrefs({ open: 'nope', dock: 'left', rightWidth: 'abc', bottomHeight: '-5' })).toEqual(
      DEFAULT_PREFS,
    )
    expect(parsePrefs({ rightWidth: '0', bottomHeight: 'NaN' })).toEqual(DEFAULT_PREFS)
  })

  it('round-trips through serialize', () => {
    const prefs = { open: true, dock: 'bottom' as const, rightWidth: 612.6, bottomHeight: null }
    const raw = serializePrefs(prefs)
    expect(raw[PREFS_KEYS.rightWidth]).toBe('613')
    expect(raw[PREFS_KEYS.bottomHeight]).toBe('')
    expect(
      parsePrefs({
        open: raw[PREFS_KEYS.open],
        dock: raw[PREFS_KEYS.dock],
        rightWidth: raw[PREFS_KEYS.rightWidth],
        bottomHeight: raw[PREFS_KEYS.bottomHeight],
      }),
    ).toEqual({ open: true, dock: 'bottom', rightWidth: 613, bottomHeight: null })
  })
})

describe('loadPrefs / savePrefs', () => {
  it('reads and writes through a storage-like object', () => {
    const store = new Map<string, string>()
    const storage = {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
    }
    savePrefs({ open: true, dock: 'right', rightWidth: 700, bottomHeight: null }, storage)
    expect(store.get(PREFS_KEYS.open)).toBe('1')
    expect(store.get(PREFS_KEYS.rightWidth)).toBe('700')
    expect(loadPrefs(storage)).toEqual({ open: true, dock: 'right', rightWidth: 700, bottomHeight: null })
  })

  it('survives a throwing storage', () => {
    const storage = {
      getItem: () => {
        throw new Error('denied')
      },
      setItem: () => {
        throw new Error('denied')
      },
    }
    expect(loadPrefs(storage as unknown as Storage)).toEqual(DEFAULT_PREFS)
    expect(() => savePrefs(DEFAULT_PREFS, storage as unknown as Storage)).not.toThrow()
  })
})

describe('resetSize / withSize / sizeOf', () => {
  it('clears only the given axis on reset', () => {
    const prefs = { open: true, dock: 'right' as const, rightWidth: 600, bottomHeight: 300 }
    expect(resetSize(prefs, 'right')).toEqual({ ...prefs, rightWidth: null })
    expect(resetSize(prefs, 'bottom')).toEqual({ ...prefs, bottomHeight: null })
  })

  it('sets and reads the size of the active axis', () => {
    const prefs = withSize(DEFAULT_PREFS, 'bottom', 350)
    expect(prefs.bottomHeight).toBe(350)
    expect(sizeOf(prefs, 'bottom')).toBe(350)
    expect(sizeOf(prefs, 'right')).toBeNull()
  })
})
