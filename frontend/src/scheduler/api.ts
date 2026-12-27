/**
 * 定时任务 API 客户端（`/api/scheduled-tasks`）。
 */
import { t } from '../i18n'
import type { ScheduledRun, ScheduledTask, ScheduledTaskSummary } from './types'

async function jsonOrThrow<T>(r: Response, fallback: string): Promise<T> {
  if (!r.ok) {
    let msg = fallback
    try {
      const j = await r.json()
      if (j?.error) msg = String(j.error)
    } catch {
      /* ignore */
    }
    throw new Error(`${msg} (${r.status})`)
  }
  return (await r.json()) as T
}

/** 列出所有定时任务（含最近一次运行摘要）。 */
export async function fetchScheduledTasks(): Promise<ScheduledTaskSummary[]> {
  const r = await fetch('/api/scheduled-tasks')
  const j = await jsonOrThrow<{ tasks?: ScheduledTaskSummary[] }>(r, t('加载定时任务失败'))
  return j?.tasks ?? []
}

/** 创建一个定时任务。 */
export async function createScheduledTask(task: ScheduledTask): Promise<ScheduledTask> {
  const r = await fetch('/api/scheduled-tasks', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(task),
  })
  return jsonOrThrow<ScheduledTask>(r, t('创建定时任务失败'))
}

/** 更新一个定时任务（服务端会 Reload cron）。 */
export async function updateScheduledTask(id: string, task: ScheduledTask): Promise<ScheduledTask> {
  const r = await fetch('/api/scheduled-tasks/' + encodeURIComponent(id), {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(task),
  })
  return jsonOrThrow<ScheduledTask>(r, t('更新定时任务失败'))
}

/** 删除一个定时任务及其运行记录。 */
export async function deleteScheduledTask(id: string): Promise<void> {
  const r = await fetch('/api/scheduled-tasks/' + encodeURIComponent(id), { method: 'DELETE' })
  await jsonOrThrow<{ ok?: boolean }>(r, t('删除定时任务失败'))
}

/** 手动触发一次。 */
export async function runScheduledTask(id: string): Promise<ScheduledRun> {
  const r = await fetch('/api/scheduled-tasks/' + encodeURIComponent(id) + '/run', { method: 'POST' })
  return jsonOrThrow<ScheduledRun>(r, t('触发定时任务失败'))
}

/** 读取运行记录（最近 200 条，最旧在前）。 */
export async function fetchScheduledTaskRuns(id: string): Promise<ScheduledRun[]> {
  const r = await fetch('/api/scheduled-tasks/' + encodeURIComponent(id) + '/runs')
  const j = await jsonOrThrow<{ runs?: ScheduledRun[] }>(r, t('加载运行记录失败'))
  return j?.runs ?? []
}
