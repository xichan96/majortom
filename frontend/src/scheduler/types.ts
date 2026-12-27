/**
 * 定时任务（docs/adr/0004-scheduled-tasks.md）的数据契约。
 *
 * 这些结构与 Go 侧 `internal/app/agent/scheduler/types.go` 的 JSON 标签一一对应，
 * 改字段需要两侧同步。
 */

/** 任务类型：脚本执行 / 智能体执行。 */
export type TaskType = 'script' | 'agent.task'

/** 运行状态。 */
export type RunStatus = 'running' | 'ok' | 'failed' | 'timeout' | 'skipped'

/** 触发来源。 */
export type RunTrigger = 'cron' | 'manual'

export interface TaskConfig {
  // script
  script?: string
  shell?: string
  env?: Record<string, string>
  // agent.task
  instruction?: string
  model?: string
  max_steps?: number
  permission_profile?: string
  session_id?: string
}

export interface ScheduledTask {
  id: string
  name: string
  type: TaskType
  schedule: string
  enabled: boolean
  timeout_seconds: number
  config: TaskConfig
  created_at: string
  updated_at: string
}

export interface ScheduledRun {
  id: string
  task_id: string
  status: RunStatus
  started_at: string
  finished_at: string
  duration_ms: number
  exit_code?: number
  output?: string
  error?: string
  trigger: RunTrigger
}

/** 列表接口返回的任务 + 最近一次运行摘要。 */
export interface ScheduledTaskSummary extends ScheduledTask {
  last_run?: ScheduledRun
}

/** 新建任务时的默认轮数上限：全局默认是「不限」，半夜跑飞会烧 token。 */
export const DEFAULT_MAX_STEPS = 100

/** 默认超时（秒）。 */
export const DEFAULT_TIMEOUT_SECONDS = 300

/** 默认权限画像：允许写文件与执行命令，但策略判定为 forbidden 的命令仍被拒。 */
export const DEFAULT_PERMISSION_PROFILE = 'auto'

/** 权限画像选项。 */
export const PERMISSION_PROFILES = ['readonly', 'ask', 'auto', 'full'] as const

/** 表单默认值。 */
export function emptyTask(): ScheduledTask {
  return {
    id: '',
    name: '',
    type: 'script',
    schedule: '0 3 * * *',
    enabled: true,
    timeout_seconds: DEFAULT_TIMEOUT_SECONDS,
    config: { shell: 'bash' },
    created_at: '',
    updated_at: '',
  }
}
