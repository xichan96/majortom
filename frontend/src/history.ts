/**
 * 历史回放：把落库的消息列表映射成消息流条目。
 *
 * 落库格式（cortex SaveContext）和实时事件流有两处差异，都在这里抹平：
 * 1. 带图片的输入被包成 `Input: {"input":…,"role":"user","parts":[…]}`
 *    （图片是 image_data 分片）。要拆回文本 + 图片附件，否则用户气泡里是整段 JSON、
 *    图片也不显示。
 * 2. 一轮的工具调用被打平：最终回复那条 assistant 消息同时带着整轮 ToolCalls，
 *    tool 结果排在后面。真实先后是「先调工具 → 最后给出回复」，所以先推工具卡片再推文本。
 */
import { displayUserContent } from './skillPrompt'
import type { Attachment, Item, RawMsg } from './types'

let seq = 0
const uid = () => `h${Date.now()}_${++seq}`

export interface ParsedInput {
  text: string
  attachments: Attachment[]
}

/** 解析 cortex 记忆适配器写入的 `Input: {...}` 包装；不是这个格式返回 null。 */
export function parseInputEnvelope(content: string): ParsedInput | null {
  const prefix = 'Input: '
  if (!content.startsWith(prefix)) return null
  let raw: unknown
  try {
    raw = JSON.parse(content.slice(prefix.length))
  } catch {
    return null
  }
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null
  const env = raw as { input?: unknown; parts?: unknown }
  const texts: string[] = []
  const attachments: Attachment[] = []
  if (Array.isArray(env.parts)) {
    for (const item of env.parts) {
      if (!item || typeof item !== 'object') continue
      const part = item as {
        type?: unknown
        text?: unknown
        image_data?: { data?: unknown; mime_type?: unknown }
      }
      if (part.type === 'text' && typeof part.text === 'string' && part.text.trim() !== '') {
        texts.push(part.text)
      } else if (part.type === 'image_data' && part.image_data && typeof part.image_data.data === 'string') {
        attachments.push({
          mime_type:
            typeof part.image_data.mime_type === 'string' ? part.image_data.mime_type : 'image/png',
          data: part.image_data.data,
        })
      }
    }
  }
  if (typeof env.input === 'string' && env.input.trim() !== '') texts.push(env.input)
  if (texts.length === 0 && attachments.length === 0) return null
  return { text: texts.join('\n'), attachments }
}

export function mapHistory(raw: RawMsg[]): Item[] {
  const out: Item[] = []
  const toolIndex = new Map<string, number>()
  for (const m of raw) {
    const role = m.Role || m.role || ''
    const content = m.Content ?? m.content ?? ''
    // 回合标识：新写入的消息带 turn_id；旧会话历史没有，不猜测归属。
    const turnId = m.TurnID || m.turn_id || undefined
    if (role === 'user') {
      const parsed = parseInputEnvelope(content)
      // 技能调用落库的是展开后的整段提示词；回放时还原成 /技能名 任务。
      const text = displayUserContent(parsed ? parsed.text : content)
      const attachments =
        m.Attachments && m.Attachments.length > 0 ? m.Attachments : parsed?.attachments
      out.push({
        kind: 'user',
        id: uid(),
        content: text,
        attachments: attachments && attachments.length > 0 ? attachments : undefined,
      })
    } else if (role === 'assistant') {
      for (const tc of m.ToolCalls || []) {
        const id = tc.ID || uid()
        const args = typeof tc.Arguments === 'string' ? tc.Arguments : JSON.stringify(tc.Arguments || {})
        toolIndex.set(id, out.length)
        out.push({ kind: 'tool', id, name: tc.Name || 'tool', args, status: 'completed', turnId })
      }
      if (content) out.push({ kind: 'assistant', id: uid(), content })
    } else if (role === 'tool') {
      const id = m.ToolCallID || ''
      const idx = toolIndex.get(id)
      if (idx !== undefined && out[idx]?.kind === 'tool') {
        const prev = out[idx] as { name?: string; args?: string; summary?: string; turnId?: string }
        out[idx] = {
          kind: 'tool', id,
          name: m.ToolName || prev.name || 'tool',
          args: prev.args,
          summary: prev.summary,
          content,
          status: m.IsError ? 'failed' : 'completed',
          // 结果消息的 turn_id 优先，其次沿用 tool_call 那条消息的回合标识
          turnId: turnId || prev.turnId,
        }
      } else {
        out.push({ kind: 'tool', id: id || uid(), name: m.ToolName || 'tool', summary: '', content, status: m.IsError ? 'failed' : 'completed', turnId })
      }
    }
  }
  return out
}
