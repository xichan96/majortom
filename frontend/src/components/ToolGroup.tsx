/**
 * 工具轨迹组 —— 连续的工具调用收成一行的「工作轨迹」。
 *
 * 交互参照 Codex 桌面端：
 * - 全部完成后折叠成一行（步数 + 工具计数 + 总耗时），点击展开轨道列表；
 * - 执行中（`live`：所属轮次还在跑，或还有 running 步骤）自动展开、限高并自动滚到最新一步，
 *   只展开当前步骤（参数 + 结果骨架），已完成步骤保持单行，不整体撑开消息流；
 *   轮次没结束就一直展开，避免每来一个 tool_result 折一次；
 * - 失败步骤自动展开并标红；
 * - 轨道里每一步只占一行，点开才看参数 / 结果详情。
 *
 * 详情复用 ToolContentView 的参数 / 结果渲染。
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronRight, LoaderCircle } from 'lucide-react'
import { t } from '../i18n'
import type { ToolItem } from '../types'
import { describeToolStep, formatDuration, formatElapsed, summarizeTools, type ToolStepParts } from '../toolGroups'
import { FileIcon, FolderIcon } from './FileIcon'
import { ToolArgsView, ToolResultView } from './ToolContentView'

/** 工具目标：文件 / 目录路径前挂 VS Code 风格彩色图标，其余（命令、关键词）原样展示。 */
function TargetLabel({ parts }: { parts: ToolStepParts }) {
  if (!parts.target) return null
  return (
    <span className="agent-tools-target" title={parts.target}>
      {parts.targetKind === 'file' && <FileIcon path={parts.target} />}
      {parts.targetKind === 'dir' && <FolderIcon open />}
      <span className="agent-tools-target-text">{parts.target}</span>
    </span>
  )
}

function stepDuration(startedAt?: number, endedAt?: number): string {
  if (startedAt === undefined || endedAt === undefined || endedAt < startedAt) return ''
  const ms = endedAt - startedAt
  return ms < 10000 ? `${(ms / 1000).toFixed(2)}s` : formatDuration(ms)
}

/** 单步详情：参数摘要 / JSON + 结果；运行中给结果骨架。 */
function StepDetail({ tool }: { tool: ToolItem }) {
  const running = tool.status === 'running'
  return (
    <>
      {tool.args ? (
        <ToolArgsView toolName={tool.name} raw={tool.args} />
      ) : (
        tool.summary && (
          <div className="agent-tool-section">
            <div className="agent-tool-section-head">
              <span className="agent-tool-label">{t('参数')}</span>
            </div>
            <pre className="agent-tool-pre agent-tool-command">{tool.summary}</pre>
          </div>
        )
      )}
      {tool.content !== undefined && tool.content !== '' && (
        <ToolResultView raw={tool.content} failed={tool.status === 'failed'} />
      )}
      {running && (
        <div className="agent-tool-section">
          <div className="agent-tool-section-head">
            <span className="agent-tool-label">{t('结果')}</span>
          </div>
          <div className="agent-tools-skeleton" aria-hidden="true">
            <span />
            <span />
          </div>
        </div>
      )}
    </>
  )
}

export function ToolGroup({ tools, live = false }: { tools: ToolItem[]; live?: boolean }) {
  const stats = summarizeTools(tools)
  const [groupOpen, setGroupOpen] = useState<boolean | null>(null)
  // live = 所属轮次还在进行（模型还在调工具 / 思考下一步）：保持展开，轮次结束才折叠。
  const active = live || stats.running
  // 完成后折叠；执行中或有失败步骤时默认展开。用户手动切换后以用户为准。
  const open = groupOpen ?? (active || stats.failed > 0)
  const [rowOpen, setRowOpen] = useState<Record<string, boolean>>({})
  const bodyRef = useRef<HTMLDivElement>(null)

  // 执行中轨迹区限高滚动：每来新步骤就贴到底部，最新一步始终可见。
  useEffect(() => {
    if (!active) return
    const el = bodyRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [tools, active, open])

  // 执行中每秒刷新一次，让头部的工作状态（当前步骤 / 累计耗时）保持实时。
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active])

  const liveStart = useMemo(() => {
    let earliest = Infinity
    for (const tool of tools) {
      if (tool.startedAt !== undefined) earliest = Math.min(earliest, tool.startedAt)
    }
    return earliest === Infinity ? null : earliest
  }, [tools])
  const liveElapsed = active && liveStart !== null ? formatElapsed(now - liveStart) : ''
  // 工作中显示当前在做什么：有运行步骤就报工具与目标，工具间隙报等模型下一步。
  const runningTool = stats.runningIndex > 0 ? tools[stats.runningIndex - 1] : null
  const runningParts = runningTool
    ? describeToolStep(runningTool.name, runningTool.args, runningTool.summary, runningTool.content)
    : null
  const liveStatus = runningTool
    ? `${t('正在 {name}', { name: runningTool.name || t('tool') })}${runningParts?.target ? ` · ${runningParts.target}` : ''}`
    : t('模型思考中…')

  const soloTool = tools.length === 1 ? tools[0] : null
  const soloParts = soloTool
    ? describeToolStep(soloTool.name, soloTool.args, soloTool.summary, soloTool.content)
    : null
  const soloDur = soloTool ? stepDuration(soloTool.startedAt, soloTool.endedAt) : ''
  const chips = stats.counts.slice(0, 4)
  const hiddenNames = stats.counts.length - chips.length
  const duration = stats.durationMs !== null ? formatDuration(stats.durationMs) : ''
  const chevron = <ChevronRight className={`agent-tools-chevron${open ? ' open' : ''}`} />
  const spinner = <LoaderCircle className="agent-tools-spin" aria-hidden="true" />

  const head = soloTool ? (
    <button
      type="button"
      className="agent-tools-head is-solo"
      onClick={() => setGroupOpen(!open)}
      aria-expanded={open}
      title={open ? t('收起步骤详情') : t('展开步骤详情')}
    >
      {active ? spinner : chevron}
      <span className="agent-tools-name">{soloTool.name || t('tool')}</span>
      {soloParts && <TargetLabel parts={soloParts} />}
      {soloParts?.meta && (
        <span className="agent-tools-meta" title={soloParts.meta}>{soloParts.meta}</span>
      )}
      {soloTool.status === 'failed' && <span className="agent-tools-chip is-failed">{t('失败')}</span>}
      <span className="spacer" />
      {active && liveElapsed && <span className="agent-tools-dur is-live" title={t('本轮耗时')}>{liveElapsed}</span>}
      {active ? (
        <span className="agent-tools-live"><i aria-hidden="true" />{t('执行中')}</span>
      ) : (
        soloDur && <span className="agent-tools-step-dur">{soloDur}</span>
      )}
    </button>
  ) : (
    <button
      type="button"
      className="agent-tools-head"
      onClick={() => setGroupOpen(!open)}
      aria-expanded={open}
      title={open ? t('收起步骤详情') : t('展开步骤详情')}
    >
      {active ? spinner : chevron}
      {!active && <span className="agent-tools-title">{t('工作轨迹')}</span>}
      {active ? (
        <span
          className={`agent-tools-sub is-live${runningTool ? '' : ' is-waiting'}`}
          title={liveStatus}
        >
          {liveStatus}
        </span>
      ) : (
        <span className="agent-tools-sub">{t('{n} 步', { n: stats.total })}</span>
      )}
      <span className="agent-tools-chips">
        {chips.map((c) => (
          <span className="agent-tools-chip" key={c.name}>{c.name} ×{c.count}</span>
        ))}
        {hiddenNames > 0 && <span className="agent-tools-chip">+{hiddenNames}</span>}
        {active && stats.completed > 0 && (
          <span className="agent-tools-chip is-running">{t('已完成 {n} 步', { n: stats.completed })}</span>
        )}
        {stats.failed > 0 && (
          <span className="agent-tools-chip is-failed">{t('{n} 步失败', { n: stats.failed })}</span>
        )}
      </span>
      <span className="spacer" />
      {active
        ? liveElapsed && <span className="agent-tools-dur is-live" title={t('本轮耗时')}>{liveElapsed}</span>
        : duration && <span className="agent-tools-dur">{duration}</span>}
      {!active && <span className="agent-tools-hint">{open ? t('收起') : t('展开')}</span>}
    </button>
  )

  const body = open && (
    soloTool ? (
      <div ref={bodyRef} className={`agent-tools-body is-solo${active ? ' is-live' : ''}`}>
        <div className="agent-tools-detail">
          <StepDetail tool={soloTool} />
        </div>
      </div>
    ) : (
      <div ref={bodyRef} className={`agent-tools-body${active ? ' is-live' : ''}`}>
        <ol className="agent-tools-rail">
          {tools.map((tool, i) => {
            const running = tool.status === 'running'
            // 执行中默认展开当前步骤；最新一步保持展开到下一步开始，避免结果闪一下就收起。
            const detailOpen =
              running ||
              (rowOpen[tool.id] ??
                (tool.status === 'failed' || (active && i === tools.length - 1)))
            const parts = describeToolStep(tool.name, tool.args, tool.summary, tool.content)
            const dur = stepDuration(tool.startedAt, tool.endedAt)
            return (
              <li
                key={tool.id}
                className={`agent-tools-step is-${tool.status}${detailOpen ? ' open' : ''}`}
              >
                <span className="agent-tools-dot" aria-hidden="true" />
                <button
                  type="button"
                  className="agent-tools-step-head"
                  onClick={() =>
                    setRowOpen((prev) => ({ ...prev, [tool.id]: !detailOpen }))
                  }
                  disabled={running}
                  aria-expanded={detailOpen}
                >
                  <span className="agent-tools-name">{tool.name || t('tool')}</span>
                  <TargetLabel parts={parts} />
                  {parts.meta && (
                    <span className="agent-tools-meta" title={parts.meta}>{parts.meta}</span>
                  )}
                  <span className="spacer" />
                  {running ? (
                    <span className="agent-tools-live"><i aria-hidden="true" />{t('执行中')}</span>
                  ) : (
                    dur && <span className="agent-tools-step-dur">{dur}</span>
                  )}
                  {!running && <ChevronRight className="agent-tools-step-chevron" />}
                </button>
                {detailOpen && (
                  <div className="agent-tools-detail">
                    <StepDetail tool={tool} />
                  </div>
                )}
              </li>
            )
          })}
        </ol>
      </div>
    )
  )

  const tone = active ? ' is-running' : stats.failed > 0 ? ' is-failed' : ''
  return (
    <div className={`agent-tools${tone}`}>
      {head}
      {body}
    </div>
  )
}
