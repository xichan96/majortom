import { describe, expect, it } from 'vitest'
import {
  bottomDetailMode,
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

describe('bottomDetailMode', () => {
  it('keeps the detail column on the right for wide/medium, sheet on narrow', () => {
    expect(bottomDetailMode('wide')).toBe('side')
    expect(bottomDetailMode('medium')).toBe('side')
    expect(bottomDetailMode('narrow')).toBe('sheet')
  })
})

describe('overlayMode', () => {
  it('is only for right dock on medium/narrow', () => {
    expect(overlayMode('wide', 'right')).toBe(false)
    expect(overlayMode('medium', 'right')).toBe(true)
    expect(overlayMode('narrow', 'right')).toBe(true)
    expect(overlayMode('medium', 'bottom')).toBe(false)
    expect(overlayMode('narrow', 'bottom')).toBe(false)
  })
})

describe('sheetMode / resizerEnabled', () => {
  it('narrow is always a full-height sheet without a resizer', () => {
    expect(sheetMode('narrow')).toBe(true)
    expect(resizerEnabled('narrow', 'right')).toBe(false)
    expect(resizerEnabled('narrow', 'bottom')).toBe(false)
  })

  it('medium hides the right resizer but keeps the bottom one', () => {
    expect(resizerEnabled('medium', 'right')).toBe(false)
    expect(resizerEnabled('medium', 'bottom')).toBe(true)
  })

  it('wide keeps both', () => {
    expect(resizerEnabled('wide', 'right')).toBe(true)
    expect(resizerEnabled('wide', 'bottom')).toBe(true)
  })
})

describe('resizerOrientation / label', () => {
  it('right dock is vertical, bottom dock is horizontal', () => {
    expect(resizerOrientation('right')).toBe('vertical')
    expect(resizerOrientation('bottom')).toBe('horizontal')
    expect(resizerLabel('right')).toContain('宽度')
    expect(resizerLabel('bottom')).toContain('高度')
  })
})

describe('layoutClasses', () => {
  it('maps mode + dock to class names shared with CSS', () => {
    expect(layoutClasses('wide', 'right', true)).toBe('layout-wide dock-right')
    expect(layoutClasses('medium', 'right', true)).toBe('layout-medium dock-right is-overlay')
    expect(layoutClasses('medium', 'bottom', true)).toBe('layout-medium dock-bottom')
    expect(layoutClasses('narrow', 'bottom', true)).toBe('layout-narrow dock-bottom is-sheet detail-sheet')
    expect(layoutClasses('wide', 'bottom', false)).toBe('layout-wide dock-bottom inspector-closed')
  })
})
