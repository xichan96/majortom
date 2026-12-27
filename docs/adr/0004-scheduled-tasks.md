# 4. Scheduled tasks

- Status: Accepted
- Date: 2026-02-14
- Deciders: @xichan96

## Context

majortom 目前**没有任何调度能力**。全仓 `grep -rn "cron|schedul|定时"` 在 `internal/`、
`cmd/`、`tui/` 下只有两处无关命中：`internal/app/agent/core/toolchain_concurrency_unix_test.go:39`
的注释，和 `tui/dotmatrix.go:113` 的帧调度。

用户诉求：定时执行两类任务 —— **脚本执行** 与 **智能体执行**，入口放在 Web 控制台右侧面板
（与「工作区文件」「Trace」同级），并且**定时任务不弹审批**。

参考实现是 dojo 的 `internal/app/scheduler/`（`engine.go` + `task_script.go`）与
`internal/app/agent/task/task.go`。dojo 是服务端多用户产品，majortom 是 local-first 单进程
工具，因此本设计**裁剪掉** dojo 的多租户字段（`CreatedBy`、配额闸门、飞书投递），
**保留**它的安全细节（不继承 `os.Environ()`、进程组 kill、头尾环形缓冲）。

### 为什么「不弹审批」是有风险的

`Runtime.approver`（`internal/app/agent/core/runtime.go:76`）唯一实现是 `wsApprover`
（`cmd/server/handler/agent_ws.go:102`），它把 `approval_request` 推给 WebSocket 并
`c.wait(ctx, id)` 阻塞等浏览器响应。定时任务在半夜跑、没有 WS 连接 → 永久阻塞到超时。

但直接「放行一切」等于让 LLM 在无人看管时拿到完整写权限。所以本 ADR 的决策是**两层**：
非交互 approver（不弹窗）+ 默认 `auto` 画像（允许写，但 forbidden 命令仍被拒）。

## Decision

### 1. 新增 `internal/app/agent/scheduler/` 包

落在 `internal/app` 之下（用户指定），与 `core` 平级，可 import `core` 与
`adapters/store`；**不得** import `cmd`/`tui`/`frontend`（`scripts/check-layers.sh` L4 规则）。

```
internal/app/agent/scheduler/
  types.go        # Task / TaskConfig / Run + Validate()
  store.go        # tasks.json 原子写、runs/*.jsonl 追加与裁剪
  engine.go       # cron 注册、Reload、running 互斥、超时
  runner.go       # 按 Type 分发
  task_script.go  # script 类型
  task_agent.go   # agent.task 类型
  approver.go     # allowAllApprover
  registry.go     # 类型注册表
```

### 2. 定时任务不弹审批，默认 `auto` 画像（允许写）

- 定时任务的 runtime 挂 `allowAllApprover`：`Approve()` 直接返回 `true`，不弹窗。
- **只挂在定时任务的 runtime 上**（`NewSessionRuntime` 建独立实例后赋值），绝不改 host 的
  `rt.approver`。用户正常对话的审批流程零影响。
- **默认 `permission_profile = auto`**：允许写文件、允许执行命令，但策略判定为
  `forbidden` 的命令仍然被拒（`bridge.go:142`）。

`auto` 画像的实际效果（`internal/app/agent/policy/bridge.go`）：

| 位置 | 行为 |
|---|---|
| `commandDecision` `:141` | `forbidden` 仍 deny，其余 **allow** |
| `authorizeWrite` `:325` | **allow** |
| `full` 分支 | 直接 allow，连 forbidden 也不拦 |

注意：`auto` / `full` 画像下 **approver 根本不会被调用** —— 放行是画像直接给的，
`allowAllApprover` 只在用户显式把画像改成 `ask`（或留空走 `approval_mode`）时才生效。

**不用 `full`**：`full` 连 `forbidden` 命令都放行，`auto` 保留了策略层最后一道拦截。

### 3. 轮数上限复用 `MaxSteps`

`internal/config/config.go:25` 已有 `MaxSteps int \`toml:"max_steps"\``，注释写明
`<= 0 表示单轮不限步数（默认）`。它是**单轮内模型迭代次数**上限，正是「调用轮数」。

`NewSessionRuntime`（`core/session_runtime.go:43`）是**值拷贝** `parent.Config`，
所以任务执行前直接覆写即可，用户会话与定时任务互不影响：

```go
rt.Config.MaxSteps = task.Config.MaxSteps
```

约定：`max_steps <= 0` 表示继承全局 `config.toml` 的值。**但前端表单给非零默认值 100**，
因为全局默认是「不限」—— 半夜跑飞会烧 token。

### 4. 会话隔离

- 定时任务必须走 `NewSessionRuntime(parent, sessionID)` 建**独立 runtime**，
  不能复用 host 的 `rt.Agent`。原因：`rt.Agent.OnEvent` 是全局单点
  （`agent_ws.go:513` 直接赋值、结束时置 nil），并发会互相覆盖回调。
- 每跑一次新建一次性会话（`core.NewEmptySession(st)`，`core/sessions.go:151`），
  跑完不保留，避免污染用户的会话列表。
- 任务定义里可选 `session_id` 复用已有会话（默认留空 = 一次性）。

### 5. 数据模型

```go
type Task struct {
    ID          string     `json:"id"`            // 12-hex，生成后不可变
    Name        string     `json:"name"`
    Type        string     `json:"type"`          // "script" | "agent.task"
    Schedule    string     `json:"schedule"`      // cron 5 段（分 时 日 月 周）
    Enabled     bool       `json:"enabled"`
    TimeoutSecs int        `json:"timeout_seconds"` // 默认 300，上限 3600
    Config      TaskConfig `json:"config"`
    CreatedAt   time.Time  `json:"created_at"`
    UpdatedAt   time.Time  `json:"updated_at"`
}

type TaskConfig struct {
    // script
    Script string            `json:"script,omitempty"`
    Shell  string            `json:"shell,omitempty"` // "sh" | "bash"，默认 bash
    Env    map[string]string `json:"env,omitempty"`   // 最多 20 项，8KB
    // agent.task
    Instruction       string `json:"instruction,omitempty"`
    Model             string `json:"model,omitempty"`
    MaxSteps          int    `json:"max_steps,omitempty"`          // <=0 = 继承全局；前端默认 100
    PermissionProfile string `json:"permission_profile,omitempty"` // 默认 auto
    SessionID         string `json:"session_id,omitempty"`         // 留空 = 一次性会话
}

type Run struct {
    ID         string    `json:"id"`
    TaskID     string    `json:"task_id"`
    Status     string    `json:"status"` // running|ok|failed|timeout|skipped
    StartedAt  time.Time `json:"started_at"`
    FinishedAt time.Time `json:"finished_at"`
    DurationMS int64     `json:"duration_ms"`
    ExitCode   int       `json:"exit_code,omitempty"`
    Output     string    `json:"output,omitempty"` // 头尾各 4KB 截断
    Error      string    `json:"error,omitempty"`
    Trigger    string    `json:"trigger"` // cron | manual
}
```

校验规则（`Validate()`）：`Type` 必须已注册；`Schedule` 必须能被 `cron.ParseStandard`
解析；`TimeoutSecs` `<=0` → 300、`>3600` 拒绝；`Script` 非空且 ≤64KB；`Env` ≤20 项、
序列化 ≤8KB；`Instruction` 非空且 ≤16KB；`MaxSteps <0` → 视作 0；`PermissionProfile`
空 → `auto`、非法值拒绝。

持久化布局：

```
<data_dir>/scheduled_tasks/
  tasks.json          # []Task，临时文件 + os.Rename 原子写
  runs/<task_id>.jsonl # 追加写，保留最近 200 条（已确认）
```

**启动恢复**：`Engine.Start()` 读 `tasks.json` 注册 cron；扫描 `runs/*.jsonl`，把残留的
`status: "running"` 标为 `failed`（进程上次被强杀）。

### 6. 调度引擎

新增依赖 `github.com/robfig/cron/v3`（dojo 在用）。

**不用** `cron.WithChain(cron.SkipIfStillRunning(...))` —— 那个 logger 在 `Reload()` 时
会重置，语义不可靠。改为自己维护 `running map[string]bool`：

```go
func (e *Engine) fire(task *Task) {
    e.mu.Lock()
    if e.running[task.ID] {
        e.mu.Unlock()
        e.recordRun(task.ID, Run{Status: "skipped", Trigger: "cron"})
        return
    }
    e.running[task.ID] = true
    e.mu.Unlock()
    defer func() {
        e.mu.Lock()
        delete(e.running, task.ID)
        e.mu.Unlock()
    }()
    e.runner.Run(task)
}
```

超时用 `context.WithTimeout(ctx, time.Duration(task.TimeoutSecs)*time.Second)` 包住整个
`runner.Run`。手动触发（`POST /api/scheduled-tasks/:id/run`）走同一条路径，
`Trigger: "manual"`，**不受** `running` 互斥保护。

### 7. `script` 类型的三条安全细节（照搬 dojo）

- **不继承 `os.Environ()`**。只注入最小环境：`PATH`、`HOME`、`TMPDIR`、`LANG`，
  加上任务定义里的 `Env`。防止 `API_KEY` 等被脚本带到运行记录里。
- **进程组 kill**：`cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`，
  超时后 `syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)`，`cmd.WaitDelay` 兜底。
  否则孙进程会挂住管道。
- **输出截断**：头 4KB + 尾 4KB 的环形缓冲，内存占用恒定。
- 工作目录 `<data_dir>/scheduled_tasks/scripts`，权限 0700。

**不复用** `core.Runtime.RunShell`（`core/shell.go:18`）：它的 `cmd.Env = os.Environ()`
会泄漏环境变量，超时固定 120s，输出用 `cappedBuffer`（只留头部）。场景不同，各自实现。

### 8. `agent.task` 实现要点

```go
func (r *Runner) runAgentTask(ctx context.Context, task *Task) (Run, error) {
    sessionID := task.Config.SessionID
    if sessionID == "" {
        id, err := core.NewEmptySession(r.rt.Store)
        if err != nil { return Run{}, err }
        sessionID = id
    }
    srt, err := core.NewSessionRuntime(r.rt, sessionID)
    if err != nil { return Run{}, err }
    defer srt.Close()

    if task.Config.Model != "" { srt.Config.Model = task.Config.Model }
    if task.Config.MaxSteps > 0 { srt.Config.MaxSteps = task.Config.MaxSteps }
    if p := task.Config.PermissionProfile; p != "" {
        if err := srt.SetPermissionProfile(p); err != nil { return Run{}, err }
    }
    srt.SetApprover(allowAllApprover{})   // 见下：必须同时改两处引用

    var out strings.Builder
    srt.Agent.OnEvent = func(ev core.Event) {
        if ev.Type == "assistant" { out.WriteString(ev.Content) }
    }
    err = srt.Agent.RunTurnWithAttachments(ctx, task.Config.Instruction, nil)
    return Run{Output: truncate(out.String(), 4096)}, err
}
```

**需要新增的 core 方法**（`approver` 是私有字段，无 setter）：

```go
// core/runtime.go
// SetApprover 替换本 runtime 的审批器。仅用于无人值守场景（定时任务），
// 调用方负责保证不污染 host runtime。
func (rt *Runtime) SetApprover(a policy.Approver) {
    rt.mu.Lock()
    defer rt.mu.Unlock()
    rt.approver = a
    if rt.Toolbox != nil {
        rt.Toolbox.Approver = a   // 必须同步：buildBridge 读的是 Toolbox.Approver
    }
}
```

**审批器有两份引用，必须同时改**。`NewSessionRuntime` 建完 runtime 后
（`session_runtime.go:69-71`）把 `rt.approver` 拷进 `rt.Toolbox.Approver`，而
`buildBridge()`（`session_runtime.go:158`）里 `BridgeHost.Approver` 是
`func() Approver { return rt.Toolbox.Approver }` —— 真正被调用的是 **Toolbox 上那份**。
只改 `rt.approver` 不会生效。

### 9. HTTP API 与前端入口

路由组 `/api/scheduled-tasks`（`cmd/server/router/router.go`）：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/scheduled-tasks` | 列出所有任务（含最近一次运行摘要） |
| POST | `/api/scheduled-tasks` | 创建任务 |
| GET | `/api/scheduled-tasks/:id` | 单个任务详情 |
| PUT | `/api/scheduled-tasks/:id` | 更新任务（会 Reload cron） |
| DELETE | `/api/scheduled-tasks/:id` | 删除任务 + 其运行记录 |
| POST | `/api/scheduled-tasks/:id/run` | 手动触发一次 |
| GET | `/api/scheduled-tasks/:id/runs` | 运行记录（最近 200 条，超出时裁剪） |

**前端入口**：右侧面板第三个 tab，与「工作区文件」「Trace」同级
（`frontend/src/inspector/InspectorPanel.tsx:51`）：

```ts
export type RightPanelTab = 'files' | 'inspector' | 'tasks'

const RIGHT_TABS = [
  { id: 'files',     label: '工作区文件', icon: FolderTree },
  { id: 'inspector', label: 'Trace',      icon: Activity },
  { id: 'tasks',     label: '定时任务',   icon: Clock },   // 新增
]
```

配套：`App.tsx:584` 的按钮 title/aria-label、`i18n.ts:125` 文案、
新增 `frontend/src/scheduler/`（面板 + types + api）、`frontend/dist/` 必须重新构建提交。
懒挂载参考 `filesMounted` 的做法（`InspectorPanel.tsx:107`）。

## Consequences

- **更容易**：定时备份 / 清理 / 巡检这类脚本任务零风险落地；`agent.task` 复用现有
  `RunTurnWithAttachments`、`MaxSteps`、`PermissionProfile`，不新造概念。
- **更硬**：新增一条绕过审批的路径。缓解手段是「只挂定时任务 runtime」+「默认 `auto`
  （forbidden 仍拒）」+「轮数上限 100」+「总超时」四道闸。
- **要改的契约**：`Task`/`Run` 的 JSON 结构被 Go 与 TypeScript 共享，改字段需两侧同步。
- **要付的成本**：新增 `robfig/cron/v3` 依赖；`docs/dev-map.md` 路由表、
  `README.md` route 列表、`cmd/server/router/router_test.go` 需同 PR 更新。
- **明确不做**：分布式调度 / 多实例防重复触发；任务依赖编排；失败重试；
  站内通知 / 飞书投递（majortom 没有通知通道）；TUI 侧任务管理界面
  （TUI 不是长时间运行的进程，退出后 cron 就停了，做入口没有意义）。

## Alternatives considered

- **定时任务复用 `auto` 审批模式**。等于让 LLM 无人看管时拿完整写权限，且
  `auto` 模式下 approver 不被调用，连审计都少一层。被否决。
- **非交互 approver 默认拒绝**。安全但定时任务只能做只读的事，价值被削掉大半。
  被否决，改为「默认 `auto` 画像 + approver 放行」的组合。
- **默认 `readonly` 画像**。定时任务连写文件都做不了，实用价值太低。被否决，默认 `auto`。
- **默认 `full` 画像**。连 `forbidden` 命令都放行，安全边界太薄。被否决，用 `auto`。
- **复用 `core.Runtime.RunShell` 跑脚本**。`cmd.Env = os.Environ()` 泄漏环境变量，
  超时固定 120s，输出只留头部。被否决。
- **用 `cron.WithChain(cron.SkipIfStillRunning(...))`**。logger 在 `Reload()` 时重置，
  语义不可靠。被否决，改为自维护 `running` map。
- **把调度器放在 `cmd/server/`**。L6 层，无法被 `internal/app` 复用，且违反分层规则。
  被否决，放 `internal/app/agent/scheduler/`。
- **TUI 侧也做任务管理入口**。TUI 不是常驻进程，退出即调度停止，入口没有意义。
  被否决，第一版只做 Web 控制台。
