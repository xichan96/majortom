/**
 * 本轮/累计用量徽标（移植自 dojo `UsageBadge.tsx`）。
 *
 * ⚠️ 用量没来过就不显示：缺失时界面不展示用量，**不要显示 0 冒充已知**。
 * 一个恒为 0 的 token 计数比没有更糟——用户会以为 agent 免费，或者以为统计坏了。
 */
import { Coins, Hash } from 'lucide-react'
import { t } from '../i18n'
import { formatCost, formatTokens } from '../usageFormat'

export interface AgentUsage {
  tokens: number
  promptTokens?: number | null
  completionTokens?: number | null
  costUsd?: number | null
  currency?: string | null
}

/** 悬浮提示：给出分类明细；上游没给的类别直接省略（不显示 0）。 */
function breakdownTitle(usage: AgentUsage): string {
  const parts: string[] = []
  if (usage.promptTokens != null) parts.push(`${t('输入')} ${formatTokens(usage.promptTokens)}`)
  if (usage.completionTokens != null) parts.push(`${t('输出')} ${formatTokens(usage.completionTokens)}`)
  return parts.length > 0 ? `${t('Token 用量：')}${parts.join(' · ')}` : t('Token 用量')
}

export function UsageBadge({ usage }: { usage: AgentUsage | null }) {
  if (!usage || usage.tokens <= 0) return null
  const cost = formatCost(usage.costUsd, usage.currency)
  return (
    <span className="agent-usage" title={breakdownTitle(usage)}>
      <Hash />
      {formatTokens(usage.tokens)} tokens
      {cost && (
        <>
          <span className="agent-usage-sep">·</span>
          <Coins />
          {cost}
        </>
      )}
    </span>
  )
}
