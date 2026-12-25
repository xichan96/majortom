/**
 * 技能调用在历史里的呈现。
 *
 * `/skill <name> <task>` 会被服务端展开成一大段技能提示词（`<skill name="…">` 正文 +
 * 末尾的 `User request: …` / `用户请求：…`）再作为 user 消息落库。回放历史时不能把
 * 整段正文摊进对话气泡，要还原成用户当时敲的 `/技能名 任务`（与 TUI `displayUserContent` 一致）。
 */

const SKILL_MARKER = '<skill name="'
const REQUEST_MARKERS = ['User request: ', '用户请求：']

export interface SkillInvocation {
  name: string
  request: string
}

/** 解析展开后的技能提示；不是技能提示时返回 null。 */
export function parseSkillInvocation(content: string): SkillInvocation | null {
  const idx = content.indexOf(SKILL_MARKER)
  if (idx < 0) return null
  const rest = content.slice(idx + SKILL_MARKER.length)
  const end = rest.indexOf('"')
  if (end <= 0) return null
  const name = rest.slice(0, end)
  let request = ''
  // 请求在提示词末尾；用 lastIndexOf，避免技能正文里出现同名文字时误判。
  for (const marker of REQUEST_MARKERS) {
    const at = content.lastIndexOf(marker)
    if (at >= 0) {
      request = content.slice(at + marker.length).trim()
      break
    }
  }
  return { name, request }
}

/** 历史里的 user 消息 → 展示文本：技能提示还原成 `/技能名 任务`，其余原样返回。 */
export function displayUserContent(content: string): string {
  const inv = parseSkillInvocation(content)
  if (!inv) return content
  return inv.request ? `/${inv.name} ${inv.request}` : `/${inv.name}`
}
