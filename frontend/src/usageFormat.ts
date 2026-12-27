/**
 * 用量展示的共用格式化（移植自 dojo `usageFormat.ts`）。
 *
 * 标题栏的 UsageBadge 与消息行的用量徽标必须用同一套口径，否则同一条消息
 * 刷新前后显示会不一致。
 */

export function formatTokens(tokens: number): string {
  if (!Number.isFinite(tokens) || tokens <= 0) return '0'
  if (tokens < 1000) return String(tokens)
  if (tokens < 1_000_000) return `${(tokens / 1000).toFixed(1)}k`
  return `${(tokens / 1_000_000).toFixed(2)}M`
}

/**
 * 成本展示：未知（null/0）返回 null——不拿 0 冒充已知。
 * 与 majortom 后端一致，成本以美元计价（`cost_usd`）。
 */
export function formatCost(amount: number | null | undefined, currency?: string | null): string | null {
  if (amount === null || amount === undefined || amount <= 0) return null
  if (currency === 'CNY' || currency === 'RMB') return `¥${amount.toFixed(4)}`
  if (currency && currency !== 'USD') return `${currency} ${amount.toFixed(4)}`
  return `$${amount.toFixed(4)}`
}
