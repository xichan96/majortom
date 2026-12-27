/**
 * 定时任务面板（右侧面板第三个 tab，docs/adr/0004-scheduled-tasks.md §9）。
 *
 * 列表 + 新建/编辑表单 + 手动触发 + 运行记录。与「工作区文件」「Trace」同级，
 * 复用 Inspector 的右侧停靠外壳与 `.insp-*` 样式。
 */
import { useCallback, useEffect, useState } from 'react'
import { Clock, Play, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { t } from '../i18n'
import {
  createScheduledTask,
  deleteScheduledTask,
  fetchScheduledTaskRuns,
  fetchScheduledTasks,
  runScheduledTask,
  updateScheduledTask,
} from './api'
import {
  DEFAULT_MAX_STEPS,
  DEFAULT_PERMISSION_PROFILE,
  DEFAULT_TIMEOUT_SECONDS,
  PERMISSION_PROFILES,
  emptyTask,
  type ScheduledRun,
  type ScheduledTask,
  type ScheduledTaskSummary,
} from './types'

/** 状态 chip 的文案与配色。 */
function runStatusChip(status: string): { text: string; cls: string } {
  switch (status) {
    case 'ok':
      return { text: t('成功'), cls: 'chip chip-mint' }
    case 'failed':
      return { text: t('失败'), cls: 'chip chip-coral' }
    case 'timeout':
      return { text: t('超时'), cls: 'chip chip-amber' }
    case 'skipped':
      return { text: t('已跳过'), cls: 'chip' }
    case 'running':
      return { text: t('运行中'), cls: 'chip' }
    default:
      return { text: status, cls: 'chip' }
  }
}

function formatTime(iso: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString()
}

function formatDuration(ms: number): string {
  if (!ms || ms < 0) return '—'
  if (ms < 1000) return `${ms} ms`
  return `${(ms / 1000).toFixed(1)} s`
}

export function ScheduledTasksPanel() {
  const [tasks, setTasks] = useState<ScheduledTaskSummary[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [draft, setDraft] = useState<ScheduledTask | null>(null)
  const [runsFor, setRunsFor] = useState<string | null>(null)
  const [runs, setRuns] = useState<ScheduledRun[]>([])
  const [busy, setBusy] = useState(false)

  const reload = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setTasks(await fetchScheduledTasks())
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void reload()
  }, [reload])

  const openRuns = async (id: string) => {
    setRunsFor(id)
    try {
      setRuns(await fetchScheduledTaskRuns(id))
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setRuns([])
    }
  }

  const save = async () => {
    if (!draft) return
    setBusy(true)
    setError('')
    try {
      if (draft.id) {
        await updateScheduledTask(draft.id, draft)
      } else {
        await createScheduledTask(draft)
      }
      setDraft(null)
      await reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const remove = async (id: string) => {
    setBusy(true)
    try {
      await deleteScheduledTask(id)
      if (runsFor === id) setRunsFor(null)
      await reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const trigger = async (id: string) => {
    setBusy(true)
    try {
      await runScheduledTask(id)
      await reload()
      if (runsFor === id) await openRuns(id)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const patch = (p: Partial<ScheduledTask>) => setDraft((d) => (d ? { ...d, ...p } : d))
  const patchConfig = (p: Partial<ScheduledTask['config']>) =>
    setDraft((d) => (d ? { ...d, config: { ...d.config, ...p } } : d))

  return (
    <div className="insp-task-pane insp-pane" role="tabpanel" id="right-panel-tasks" aria-labelledby="right-tab-tasks">
      <div className="insp-head">
        <div className="insp-head-row">
          <span className="insp-title">
            <Clock aria-hidden="true" />
            {t('定时任务')}
          </span>
          <span className="chip">{tasks.length}</span>
          <span className="spacer" />
          <button
            type="button"
            className="btn btn-sm btn-ghost"
            title={t('刷新')}
            aria-label={t('刷新')}
            onClick={() => void reload()}
          >
            <RefreshCw />
          </button>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => setDraft(emptyTask())}
            disabled={busy}
          >
            <Plus />
            {t('新建任务')}
          </button>
        </div>
      </div>

      {error && (
        <div className="insp-error" role="alert">
          <span>{error}</span>
        </div>
      )}

      {draft && (
        <div className="insp-task-form">
          <label>
            {t('名称')}
            <input
              type="text"
              value={draft.name}
              onChange={(e) => patch({ name: e.target.value })}
              placeholder={t('例如：每日备份')}
            />
          </label>
          <label>
            {t('类型')}
            <select
              value={draft.type}
              onChange={(e) => patch({ type: e.target.value as ScheduledTask['type'] })}
            >
              <option value="script">{t('脚本执行')}</option>
              <option value="agent.task">{t('智能体执行')}</option>
            </select>
          </label>
          <label>
            {t('调度（cron 5 段）')}
            <input
              type="text"
              value={draft.schedule}
              onChange={(e) => patch({ schedule: e.target.value })}
              placeholder="0 3 * * *"
            />
          </label>
          <label>
            {t('超时（秒）')}
            <input
              type="number"
              min={1}
              max={3600}
              value={draft.timeout_seconds || DEFAULT_TIMEOUT_SECONDS}
              onChange={(e) => patch({ timeout_seconds: Number(e.target.value) })}
            />
          </label>
          <label className="insp-task-check">
            <input
              type="checkbox"
              checked={draft.enabled}
              onChange={(e) => patch({ enabled: e.target.checked })}
            />
            {t('启用')}
          </label>

          {draft.type === 'script' ? (
            <>
              <label>
                {t('脚本')}
                <textarea
                  rows={6}
                  value={draft.config.script ?? ''}
                  onChange={(e) => patchConfig({ script: e.target.value })}
                  placeholder={'#!/usr/bin/env bash\necho hello'}
                />
              </label>
              <label>
                {t('Shell')}
                <select
                  value={draft.config.shell ?? 'bash'}
                  onChange={(e) => patchConfig({ shell: e.target.value })}
                >
                  <option value="bash">bash</option>
                  <option value="sh">sh</option>
                </select>
              </label>
            </>
          ) : (
            <>
              <label>
                {t('指令')}
                <textarea
                  rows={6}
                  value={draft.config.instruction ?? ''}
                  onChange={(e) => patchConfig({ instruction: e.target.value })}
                  placeholder={t('给智能体的任务描述')}
                />
              </label>
              <label>
                {t('轮数上限')}
                <input
                  type="number"
                  min={0}
                  value={draft.config.max_steps ?? DEFAULT_MAX_STEPS}
                  onChange={(e) => patchConfig({ max_steps: Number(e.target.value) })}
                />
              </label>
              <label>
                {t('权限画像')}
                <select
                  value={draft.config.permission_profile ?? DEFAULT_PERMISSION_PROFILE}
                  onChange={(e) => patchConfig({ permission_profile: e.target.value })}
                >
                  {PERMISSION_PROFILES.map((p) => (
                    <option key={p} value={p}>
                      {p}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                {t('模型（可选）')}
                <input
                  type="text"
                  value={draft.config.model ?? ''}
                  onChange={(e) => patchConfig({ model: e.target.value })}
                />
              </label>
              <label>
                {t('会话 ID（留空 = 一次性会话）')}
                <input
                  type="text"
                  value={draft.config.session_id ?? ''}
                  onChange={(e) => patchConfig({ session_id: e.target.value })}
                />
              </label>
            </>
          )}

          <div className="insp-task-actions">
            <button type="button" className="btn btn-sm btn-solid" onClick={() => void save()} disabled={busy}>
              {t('保存')}
            </button>
            <button type="button" className="btn btn-sm btn-ghost" onClick={() => setDraft(null)} disabled={busy}>
              {t('取消')}
            </button>
          </div>
        </div>
      )}

      <div className="insp-content">
        {loading && <div className="insp-empty">{t('加载中…')}</div>}
        {!loading && tasks.length === 0 && !draft && (
          <div className="insp-empty">{t('暂无定时任务')}</div>
        )}
        {tasks.map((task) => (
          <div className="insp-task-row" key={task.id}>
            <div className="insp-task-main">
              <span className="insp-task-name">{task.name || task.id}</span>
              <span className="chip">{task.type}</span>
              <span className={`chip${task.enabled ? ' chip-mint' : ''}`}>
                {task.enabled ? t('已启用') : t('已停用')}
              </span>
              <code className="insp-task-cron">{task.schedule}</code>
              {task.last_run && (
                <span className={runStatusChip(task.last_run.status).cls}>
                  {runStatusChip(task.last_run.status).text} · {formatDuration(task.last_run.duration_ms)}
                </span>
              )}
            </div>
            <div className="insp-task-actions">
              <button
                type="button"
                className="btn btn-sm btn-ghost"
                title={t('立即运行')}
                aria-label={t('立即运行')}
                disabled={busy}
                onClick={() => void trigger(task.id)}
              >
                <Play />
              </button>
              <button
                type="button"
                className="btn btn-sm btn-ghost"
                onClick={() => void openRuns(task.id)}
              >
                {t('运行记录')}
              </button>
              <button
                type="button"
                className="btn btn-sm btn-ghost"
                onClick={() => setDraft({ ...task })}
              >
                {t('编辑')}
              </button>
              <button
                type="button"
                className="btn btn-sm btn-ghost"
                title={t('删除')}
                aria-label={t('删除')}
                disabled={busy}
                onClick={() => void remove(task.id)}
              >
                <Trash2 />
              </button>
            </div>
          </div>
        ))}

        {runsFor && (
          <div className="insp-task-runs">
            <div className="insp-task-runs-head">
              <b>{t('运行记录')}</b>
              <button type="button" className="btn btn-sm btn-ghost" onClick={() => setRunsFor(null)}>
                {t('关闭')}
              </button>
            </div>
            {runs.length === 0 && <div className="insp-empty">{t('暂无运行记录')}</div>}
            {[...runs].reverse().map((run) => (
              <div className="insp-run-row" key={run.id}>
                <span className={runStatusChip(run.status).cls}>{runStatusChip(run.status).text}</span>
                <span className="insp-run-time">{formatTime(run.started_at)}</span>
                <span className="insp-run-dur">{formatDuration(run.duration_ms)}</span>
                <span className="chip">{run.trigger}</span>
                {run.error && <span className="insp-run-err">{run.error}</span>}
                {run.output && <pre className="insp-run-out">{run.output}</pre>}
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  )
}
