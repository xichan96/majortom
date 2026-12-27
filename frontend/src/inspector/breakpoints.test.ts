import { describe, expect, it } from 'vitest'
import {
  layoutClasses,
  layoutMode,
  overlayMode,
  resizerEnabled,
  resizerLabel,
  resizerOrientation,
  sheetMode,
} from './breakpoints'

describe('layoutMode', () => {
  it('wide at >= 960', () => {
    expect(layoutMode(960)).toBe('wide')
    expect(layoutMode(1280)).toBe('wide')
  })

  it('medium between 640 and 959', () => {
    expect(layoutMode(959)).toBe('medium')
    expect(layoutMode(640)).toBe('medium')
  })

  it('narrow below 640', () => {
    expect(layoutMode(639)).toBe('narrow')
    expect(layoutMode(320)).toBe('narrow')
  })

  it('falls back to wide for non-finite input', () => {
    expect(layoutMode(Number.NaN)).toBe('wide')
  })
})

describe('overlayMode', () => {
  it('is only for medium/narrow (right dock is the only dock)', () => {
    expect(overlayMode('wide')).toBe(false)
    expect(overlayMode('medium')).toBe(true)
    expect(overlayMode('narrow')).toBe(true)
  })
})

describe('sheetMode / resizerEnabled', () => {
  it('narrow is always a full-height sheet without a resizer', () => {
    expect(sheetMode('narrow')).toBe(true)
    expect(resizerEnabled('narrow')).toBe(false)
  })

  it('medium hides the resizer (overlay)', () => {
    expect(resizerEnabled('medium')).toBe(false)
  })

  it('wide keeps the resizer', () => {
    expect(resizerEnabled('wide')).toBe(true)
  })
})

describe('resizerOrientation / label', () => {
  it('is always vertical with the width label', () => {
    expect(resizerOrientation()).toBe('vertical')
    expect(resizerLabel()).toContain('宽度')
  })
})

describe('layoutClasses', () => {
  it('maps mode + open to class names shared with CSS (right dock only)', () => {
    expect(layoutClasses('wide', true)).toBe('layout-wide dock-right')
    expect(layoutClasses('medium', true)).toBe('layout-medium dock-right is-overlay')
    expect(layoutClasses('narrow', true)).toBe('layout-narrow dock-right is-overlay is-sheet')
    expect(layoutClasses('wide', false)).toBe('layout-wide dock-right inspector-closed')
  })
})
