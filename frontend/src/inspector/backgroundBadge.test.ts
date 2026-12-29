import { describe, expect, it } from 'vitest'
import { buildInspectorModel, isBackgroundTaskCall, toolIndexKey } from './model'
import type { InspectorSpan, TurnMeta } from './types'

const TURN_ID = '8f4c2a1b9d3e4f60a1b2c3d4e5f60718'
const T0 = 1_766_660_000_000_000

const meta = (): TurnMeta => ({
  turnId: TURN_ID,
  turn: 1,
  startedAtUs: T0,
  endedAtUs: T0 + 10_000_000,
  status: 'ok',
  complete: true,
})

const toolSpan = (name: string, callId: string): InspectorSpan => ({
  schema: 2,
  ts_us: T0 + 1_000_000,
  kind: 'tool',
  turn_id: TURN_ID,
  call_id: callId,
  name,
  dur_us: 1000,
  status: 'ok',
})

describe('isBackgroundTaskCall', () => {
  it('recognizes background_task and Bash run_in_background/background', () => {
    expect(isBackgroundTaskCall('background_task')).toBe(true)
    expect(isBackgroundTaskCall('Bash', '{"command":"make","run_in_background":true}')).toBe(true)
    expect(isBackgroundTaskCall('Bash', '{"command":"make","background":true}')).toBe(true)
    expect(isBackgroundTaskCall('Bash', '{"command":"make"}')).toBe(false)
    expect(isBackgroundTaskCall('Read', '{"file_path":"a.go"}')).toBe(false)
    expect(isBackgroundTaskCall('Bash', 'not-json')).toBe(false)
  })
})

describe('buildInspectorModel background badge', () => {
  it('marks background_task and background Bash rows', () => {
    const index = new Map([
      [toolIndexKey(TURN_ID, 'call_bg'), { name: 'background_task', args: '{"action":"start","instruction":"x"}' }],
      [toolIndexKey(TURN_ID, 'call_bash'), { name: 'Bash', args: '{"command":"sleep 5","run_in_background":true}' }],
      [toolIndexKey(TURN_ID, 'call_read'), { name: 'Read', args: '{"file_path":"a.go"}' }],
    ])
    const model = buildInspectorModel({
      turn: meta(),
      spans: [toolSpan('background_task', 'call_bg'), toolSpan('Bash', 'call_bash'), toolSpan('Read', 'call_read')],
      toolIndex: index,
    })
    expect(model.rows.map((r) => r.background)).toEqual([true, true, false])
  })
})
