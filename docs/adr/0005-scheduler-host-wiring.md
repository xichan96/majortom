# 5. Scheduler host wiring

- Status: Accepted
- Date: 2026-12-27
- Deciders: @xichan96

## Context

ADR 0004 把定时任务引擎（`internal/app/agent/scheduler`）建在了 `cmd/server/router` 里：
`newSchedulerEngine(rt)` 由 `RegisterAPIRouter` 调用，建好 `*scheduler.Engine` 后写回
`rt.Toolbox.Scheduler`，再交给 HTTP handler。结果是**引擎的生命周期绑在 Web 路由上**。

`schedule_task` 工具的注入条件是 `rt.Scheduler() != nil`
（`internal/app/agent/core/tools.go:99`）。而 `cmd/server/run/local.go`（TUI / 纯文本 REPL）
走的是 `di.BuildRuntime`，从不经过 `router.New`，于是：

| 入口 | 引擎 | `schedule_task` 工具 |
|---|---|---|
| `majortom serve` | 有 | 有 |
| `majortom` / `majortom tui` | **nil** | **无** |

提示词里写了 `schedule_task`，`hostToolNames` 也放行了它，但工具从未被注入到 session 的
工具列表里，模型看不到也调不到 —— 用户只能在 TUI 里绕到 `curl /api/scheduled-tasks`。
这不是提示词问题，是接线位置问题。

## Decision

**引擎由运行时宿主（runtime host）创建，不由 HTTP 路由创建。**

1. `core.Options` 新增 `SchedulerHook func(rt *Runtime) ScheduleManager`。
   `NewRuntime` 在 `rebuildFactory()` **之前**调用它，把返回的 manager 写进
   `rt.Toolbox.Scheduler`。放在 factory 之前，是为了让 `schedule_task` 从第一轮起就在
   session 的工具列表里（`sessionfactory.WithSessionTools(rt.sessionTools)`）。
2. `internal/app/agent/scheduler/attach.go` 提供 `Attach(rt) agent.ScheduleManager`：
   按 `data_dir` 去重（保留 ADR 0004 的「一个 data dir 一个引擎」约束，避免测试或进程内
   重启时重复注册 cron），建 store + runner + engine 并 `Start()`。
3. `internal/di/provider.go` 的 `ProvideRuntime` 装上 `SchedulerHook: scheduler.Attach`。
   `di` 是 serve 与本地 TUI/REPL 共同经过的唯一装配点，因此两条路径行为一致。
4. `Runtime.Close` 调用 `Toolbox.Scheduler.Stop()`；`NewSessionRuntime` 把 parent 的
   scheduler 传给 per-session runtime，这样 `agent.task` 定时任务在自己的 session runtime
   里也能看到 `schedule_task`。
5. `cmd/server/router/scheduler.go` 删除；`handler.schedulerEngine()` 改为从
   `h.rt.Scheduler()` 取（类型断言回 `*scheduler.Engine`），引擎缺失时仍返回 503。
   `Handler.SetScheduler` 保留给显式注入的测试。

`ScheduleManager` 因此新增 `Stop()` 方法（`core/types.go`）。

## Consequences

- serve 与 TUI / REPL 都能用 `schedule_task`，提示词无需改动。
- 引擎归属 runtime，`Runtime.Close` 负责停 cron；不再依赖「router 被调用过」这个副作用。
- 本地进程退出后 cron 随之消失（引擎是进程内的）。要「订了就不管」需要常驻进程或系统
  调度器，本 ADR 不覆盖。
- `schedule_task` 的 cron 只有 5 个字段、没有年份，「5 分钟后提醒我」这类一次性任务仍会
  每年重复。一次性语义是 ADR 0004 的 schema 扩展，另行处理，本 ADR 不覆盖。
- `scheduler` 包不能反向 import `agent`（会成环），所以 `Attach` 留在 `scheduler` 包，
  由 `di` 引用；`agent` 包只暴露 `ScheduleManager` 类型别名。

## Alternatives considered

- **在 `run/local.go` 里单独建一个引擎**：两条路径两份实现，`schedulerByData` 的去重逻辑
  要复制一遍，后续加任务类型容易漏改一处。否决。
- **把 `Attach` 放进 `agent` 包做转发**：`agent` 已 import `scheduler` 的兄弟包，
  再加 `scheduler` 会与 `scheduler → agent` 成环（实测 `import cycle not allowed`）。否决。
- **让 `core` 直接 import `scheduler`**：同样成环（`scheduler` 需要 `agent.Runtime`）。
  维持 ADR 0004 的窄接口 + hook 方案。
