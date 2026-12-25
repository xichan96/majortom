import { describe, expect, it } from 'vitest'
import {
  formatMs,
  formatOffsetMs,
  formatPct,
  formatRowMs,
  formatTickMs,
  phaseBarPct,
  timelineLeftPct,
  timelineWidthPct,
  usToMs,
} from './format'

describe('formatMs / formatRowMs', () => {
  it('formats sub-second and second ranges', () => {
    expect(formatMs(42)).toBe('42ms')
    expect(formatMs(1234)).toBe('1.23s')
    expect(formatMs(8400)).toBe('8.40s')
    expect(formatMs(32_000)).toBe('32.0s')
    expect(formatMs(92_000)).toBe('1m 32s')
    expect(formatRowMs(8400)).toBe('8.4s')
    expect(formatRowMs(32_000)).toBe('32s')
    expect(formatRowMs(92_000)).toBe('1m 32s')
  })

  it('returns a dash for invalid input', () => {
    expect(formatMs(Number.NaN)).toBe('—')
    expect(formatRowMs(-1)).toBe('—')
  })
})

describe('usToMs', () => {
  it('converts microseconds and guards undefined', () => {
    expect(usToMs(1_500_000)).toBe(1500)
    expect(usToMs(undefined)).toBe(0)
  })
})

describe('timeline percentages', () => {
  it('computes left offset clamped to [0, 100]', () => {
    expect(timelineLeftPct(1000, 10_000)).toBe(10)
    expect(timelineLeftPct(-500, 10_000)).toBe(0)
    expect(timelineLeftPct(20_000, 10_000)).toBe(100)
    expect(timelineLeftPct(1000, 0)).toBe(0)
  })

  it('computes width with a minimum visible width', () => {
    expect(timelineWidthPct(1000, 10_000)).toBe(10)
    expect(timelineWidthPct(1, 10_000)).toBe(1.4)
    expect(timelineWidthPct(0, 10_000)).toBe(1.4)
    expect(timelineWidthPct(50_000, 10_000)).toBe(100)
  })
})

describe('phaseBarPct / formatPct / formatOffsetMs / formatTickMs', () => {
  it('scales phase bars relative to the largest phase', () => {
    expect(phaseBarPct(500, 1000)).toBe(50)
    expect(phaseBarPct(1, 1000)).toBe(2)
    expect(phaseBarPct(0, 1000)).toBe(0)
  })

  it('formats percentages and offsets', () => {
    expect(formatPct(0.456)).toBe('46%')
    expect(formatOffsetMs(3900)).toBe('+3.90 s')
    expect(formatOffsetMs(-1)).toBe('+0.00 s')
  })

  it('formats timeline ticks', () => {
    expect(formatTickMs(0)).toBe('0s')
    expect(formatTickMs(8000)).toBe('8s')
    expect(formatTickMs(1500)).toBe('1.5s')
  })
})
