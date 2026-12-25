# Web Inspector 设计文档（工具调用检查器）

- 状态：Proposed（v4，已根据第三轮评审收口全部契约）
- 日期：2026-12-25
- 原型：[docs/prototypes/inspector-prototype.html](../prototypes/inspector-prototype.html)
- 范围：`frontend/`（Web 控制台）+ `cmd/majortom/{router,handler}/` + `internal/app/agent/{core,telemetry,adapters/store}/`

> v4 相对 v3 的契约收口：
> 1. **单有序队列**：取消双队列优先发送；`seq` 入队前分配，writer 严格 FIFO；summary 通过“预留容量（必要时驱逐最旧未发送普通 span）”保证入队，被驱逐的 seq 自然形成可检测缺口。
> 2. **`turn_id` 由 core 唯一生成**：与 telemetry 开关解耦；同会话回合由 core 的 turn gate 串行；`store.BeginSessionTurn` 返回 token，`EndSessionTurn(sessionID, token)` 只清理自己的作用域。
> 3. **同会话广播订阅**：删除“只发发起连接 / per-turn 路由表”；每个会话的订阅连接都收到该会话所有回合的 trace；重连/新订阅通过 `trace_subscribed` 的 `active_turn` + `open_spans` 快照恢复进行中的行。
> 4. **反向扫描停止边界**：见到第 `limit+1` 个目标会话 `turn` summary 才停止；保证最旧选中回合的早期 span 不被截断。
> 5. **到达顺序合并规则**：任何带 `turn_id` 的事件可隐式建回合；`turn_started` 只补充元数据不覆盖已有 span；`done` 等待 turn end summary（有界超时 + seq 缺口兜底）。
> 6. **低项**：`ongoing` 在 UI 中覆盖 `unknown` 显示为 running；客户端 provisional 审批行不受服务端 span 时间不变量约束。

## 1. 目标与非目标

### 目标

在 Web 控制台增加一个类似浏览器开发者工具的 **Inspector（工具调用检查器）**：

- 以 **调用列表 + 行内瀑布条** 为主视图，展示一轮内所有 LLM / 工具 / 审批 / MCP 调用。
- 支持 **右侧停靠** 和 **底部停靠** 两种位置，两种布局都能拖动分隔把柄调整尺寸。
- 支持按类型 / 失败 / 慢调用筛选，支持搜索工具名、目标路径和参数。
- 点击任意行查看 **概览 / 参数 / 结果** 详情：
  - 概览：类型、开始偏移、耗时、状态、阶段耗时拆解（TTFT、审批等待、执行等）。
  - 参数 / 结果：复用当前工具卡片的可读摘要和 JSON 格式化能力。
- 回合运行期间可看到进行中的 LLM（含等待响应）/ 工具 / 审批行，结束后由服务端 trace 校准为权威数据。
- 历史会话在连接后加载最近回合的 trace，并与该会话历史消息按 `(turn_id, call_id)` 精确关联。
- 复用现有设计令牌、深色/浅色主题、Lucide 线性 UI 图标和 VS Code 风格彩色文件图标。
- 与消息流内的 `ToolGroup` 分工：`ToolGroup` 做「边聊边看」，Inspector 做「全局排查」，不互相替代。

### 非目标（本期不做）

- 单独的全量时序图 / Gantt 视图（已确认删除）。
- 修改 `tui/` 的展示与交互；TUI 不订阅、也不接收 trace 流量。
- 持久化 / 轮转 trace 文件；沿用现有 `toolchain.jsonl` 追加格式（新增字段向后兼容）。
- 删除会话时物理清理 trace 文件（见风险与保留策略）。
- 跨会话聚合分析、长期保留策略、trace 压缩。
- 在 trace 文件中新增工具参数 / 结果原文（继续从会话历史或 WS 事件按 `(turn_id, call_id)` 关联）。
- MCP 的实时开始事件（MCP 仍以完成 span 为准，见 §3.2）；`storage` 不进入 Inspector 与实时推送。

## 2. 原型与交互规格

原型文件：`docs/prototypes/inspector-prototype.html`（桌面尺寸视觉参考；响应式断点与实现细节以本文件 §2.4 为准，原型后续按本文档同步）。

### 2.1 整体布局

- 标题栏右侧增加 Inspector 开关按钮（`Activity` 图标），`aria-pressed` 反映开关状态。
- Inspector 打开后，对话区与 Inspector 之间渲染一个可拖拽分隔把柄。
- **右侧停靠**：对话在左、Inspector 在右，分隔把柄竖向拖拽调整宽度。
- **底部停靠**：对话在上、Inspector 在下，分隔把柄横向拖拽调整高度；宽屏下 Inspector 内部再分成左右两栏：
  - 左侧：调用列表
  - 右侧：选中项详情
- 关闭 Inspector 时隐藏把柄，对话区占满剩余空间；重新打开保持之前的停靠位置和尺寸。
- 窄屏 / 浮层 / 底部详情模式严格按 §2.4 执行。

### 2.2 Inspector 区域

1. **标题栏**
   - `Inspector` 标题、当前回合 chip（如 `Turn 3`）、实时状态 chip。
   - 停靠位置切换按钮：右侧 / 底部（`PanelRight` / `PanelBottom` 图标）。
   - 关闭按钮（`X`）。
   - 副标题显示会话 ID 和数据说明。
2. **统计条**（6 项）
   - 总耗时 / LLM / 工具·MCP / 审批等待 / 失败 / 峰值并发。
3. **工具栏**
   - 筛选：全部 / 工具 / 失败 / **慢工具 >1s**（明确排除 LLM）。
   - 搜索框：工具名、目标、路径、参数关键词。
4. **调用列表**
   - 列：状态图标、名称、目标、耗时、大小、行内瀑布条。
   - 行内瀑布条按 `start offset` 定位、按 `duration` 定宽；颜色按 kind 区分（LLM 蓝、工具绿、审批琥珀、MCP 紫、失败珊瑚红）。
   - 进行中的行显示 running 样式；被中断的行显示 cancelled / 未完成样式。
   - 选中行高亮，点击后更新详情面板。
   - 数据被截断时列表顶部显示「数据不完整（已截断 N 条）」提示；legacy 回合显示「旧格式 trace（已做兼容归一化）」提示。
5. **详情面板**
   - 标题：选中项名称、目标、标签页（概览 / 参数 / 结果）、复制按钮。
   - 概览：类型、开始、耗时、状态；阶段耗时条；结束时间、大小/用量。
   - 参数 / 结果：等宽格式化内容，失败结果标红；无法关联时显示「未记录 / 历史已裁剪，无法关联」而不是猜测。

### 2.3 分隔把柄交互

- 把柄设置 `role="separator"`、`tabindex="0"`、`aria-orientation`、`aria-label`，并**必须**同步设置 `aria-valuemin`、`aria-valuemax`、`aria-valuenow`（当前宽度或高度 px）。
- 拖拽过程中实时调整尺寸，带最小/最大约束，保证对话区域不被挤没。
- 悬停/聚焦/拖拽时高亮把柄；拖拽时全局光标锁定为 `col-resize` 或 `row-resize`，禁止选中文本。
- 双击把柄恢复该方向默认尺寸，并持久化清除显式尺寸。
- 键盘方向键每次调整 16px，调整后**立即**更新尺寸、`aria-valuenow` 并持久化到 `localStorage`。
- 尺寸和停靠位置持久化到 `localStorage`；恢复时按 `.agent-content` 实际尺寸重新 clamp。
- 浮层 / 窄屏 sheet 模式隐藏把柄并禁止拖拽（见 §2.4）。
- 拖拽期间通过直接写 CSS 变量更新尺寸（不触发列表模型重算），松手后再提交 React 状态并持久化。

### 2.4 响应式规则（JS `ResizeObserver` 为唯一判定来源）

`.agent-content` 设置 `position: relative;`。**布局模式与断点全部由 JS 读取 `.agent-content` 的实际 `clientWidth` 后计算**（常量定义在 `frontend/src/inspector/breakpoints.ts`），通过 class/data 属性应用到 CSS；CSS 不写 `@container` 阈值，也不复制断点常量：

- `layoutMode`：
  - `wide`：`width >= 960`
  - `medium`：`640 <= width < 960`
  - `narrow`：`width < 640`
- `bottomDetailMode`：`wide` 时为 `side`（左右两栏）；`medium` / `narrow` 时为 `sheet`（点击行在 Inspector 内用全宽详情替换列表，带返回按钮）。
- `overlayMode`：右侧停靠在 `medium` 与 `narrow` 下为浮层。

| `layoutMode` | 右侧停靠 | 底部停靠 | 把柄 |
|---|---|---|---|
| `wide` | 并排：对话 + Inspector 右侧 | 上下；Inspector 内部左右两栏（列表 + 详情） | 可拖拽（右 / 下） |
| `medium` | 浮层：`position: absolute; top: 0; right: 0; bottom: 0`，相对 `.agent-content` | 上下；Inspector 内部**列表全宽**，点击行切换为全宽详情（替换列表，带「返回列表」） | 右侧隐藏把柄；底部仅允许拖拽高度 |
| `narrow` | **统一全高 sheet**：Inspector 以 `position: absolute; inset: 0` 覆盖 `.agent-content`；停靠位置切换按钮隐藏；保留关闭按钮 | 与右侧停靠相同：全高 sheet 覆盖 `.agent-content`，`height: 100%`（外层页面已使用 `dvh` 适配虚拟键盘）；不显示内部左右栏 | 隐藏把柄，不允许拖拽 |

- 浮层 / sheet 的定位上下文必须是 `.agent-content`（`position: relative`），不能落到 `.agent-page`。
- 底部停靠默认高度 `clamp(300px, 42%, 420px)`，最小 200px，最大 `min(容器高度 - 160px, 100dvh - 160px)`；虚拟键盘弹出时优先保证输入框可见。
- 使用 `ResizeObserver` 监听 `.agent-content`；侧边栏折叠导致容器变宽/变窄时同样重新 clamp 和切换 `layoutMode`，不依赖 `window.resize`。
- JS 在 `ResizeObserver` 回调里先按新宽度 clamp 已保存的 `rightWidth` / `bottomHeight`，再设置 `--inspector-size` 与布局 class；尺寸状态在松手/键盘调整/断点切换后持久化。

## 3. 数据来源与口径

### 3.1 回合身份：`turn_id`（core 唯一所有权）

- **core 是 `turn_id` 的唯一所有者**，与 telemetry 开关无关。`RunTurnWithAttachments`（以及通过它进入的 `RunTurn` / TUI / CLI 路径）在回合开始时生成 **16 字节随机值的 32 位 hex `turn_id`**（例如 `8f4c2a1b9d3e4f60a1b2c3d4e5f60718`）：
  - 写入 core 的回合状态（`Runtime.currentTurnID` / `currentTurnStartedAt` / `turnOrdinal`）；
  - 通过 `store.BeginSessionTurn(sessionID, turnID)` 返回的 token 关联存储作用域；
  - 若 telemetry 启用，传给 `telemetry.NewTurn(sessionID, model, inputChars, turnID)`；
  - 通知 Runtime 的 `TraceHub`：`TurnStarted(turnID, ordinal, startedAtUS)`；
  - `RunTurnWithAttachments` 返回错误时仍保留 `rt.CurrentTurnID()` / `done.turn_id` 到回合结束。
- 即使 telemetry 关闭：`turn_id` 仍正常生成，`store` 仍给消息打标，`turn_started` / `ready.active_turn_id` / `done.turn_id` / `approval_request.turn_id` 仍正常发送；只是没有 span。
- `Event.Turn` / `TurnSummary.Turn` 仅保留为展示序号（`Turn 3` chip），**不用于**分组、去重或关联。
- 新增事件字段 `schema`：`SchemaVersion = 2`。新写入的所有事件（含 `turn` summary）自动设置 `schema: 2`；旧事件缺少 `schema` 即 v1 legacy。查询层归一化 legacy 时间语义并标记 `TurnTrace.Legacy = true`（见 §3.2 / §4.1）。
- 旧数据兼容：无 `turn_id` 的旧事件按 `(session, turn)` 尽力归属到最近的 `turn` 事件时间边界，派生命名空间键 `legacy:<session>:<turn>:<turn事件ts_us>` 并标记 `legacy: true`；不保证跨重启准确。前端对 `legacy=true` 显示提示，不做跨回合参数关联。
- `turn_id` 示例、类型与测试 fixture 统一为 **32 位 hex**。

### 3.2 遥测 span 契约、时间不变量与实时生命周期

#### 时间不变量与版本

所有 v2 事件满足：`ts_us` = **span 开始时间**，`dur_us` = 持续时间，`end = ts_us + dur_us`。修正现有实现：

- `AddApproval` / `AddPolicy` / `AddStorage` / `AddMCP`：`TSUS = now - dur`（当前 `Emit` 填的是结束时刻）。
- `ToolExecEnd`：`TSUS = at - dur`（真实执行开始），`DurUS = dur`，`PreUS = pre`；`[ts_us, ts_us+dur_us]` 是真实执行区间。
- 父 `tool` span：`ts_us` 是调用开始（含 pre / 审批等待），`dur_us` 端到端；`approval` / `policy` 区间落在父 `tool` 的 pre 窗口内，不落在 `tool_exec` 区间内。
- 并发峰值只按 `tool_exec` 真实执行区间 `[ts_us, ts_us+dur_us]` 扫描。
- `Turn.End` 使用注入时钟的同一个 `now`，保证所有 **服务端** span 的 `end <= turn.ended_at_us`。
- 客户端由 `approval_request` 生成的 provisional 审批行以客户端接收时间起算，**不受**服务端 span 时间不变量约束；它只用于运行中展示，最终 `approval` span 到达后替换。

#### legacy 归一化（v1 事件缺 `schema`）

查询层在返回前对 v1 span 做一次内存归一化（不修改原文件），并设置 `TurnTrace.Legacy = true`：

- `tool_exec`：`ts_us += pre_us`（旧值 = execStart - pre，加回 pre 得到真实执行开始）。
- `approval` / `policy` / `mcp` / `storage`：`ts_us -= dur_us`（旧值 = 写入/结束时刻，回退到开始）。
- `llm` / `tool` / `turn` 的 `ts_us` 原本就是开始时间，不变。
- 归一化后同一套阶段拆解/并发算法可复用；UI 显示 legacy 提示。测试必须覆盖一份典型 v1 JSONL fixture。

#### 实时 span 生命周期（start / end / 取消）

- `Recorder` 通过 Runtime 的 `TraceHub` 分发事件；`Turn` 在 start/end 时调用 sink，传入 `phase: "start" | "end"`。`phase=end` 写入 JSONL 并推送；`phase=start` 只推送、不写文件（并保存在 Turn 的 open span 表供快照）。实时 start 事件也带 `schema: 2` 和 `turn_id`。
- start 产生时机：
  - `llm`：在“下一请求开始时刻已知”时立即发 start，并登记到 open span 表：
    - 回合开始（`NewTurn` / `BeginLLM(t.start)`）：iteration=1，`ts_us=turn start`；
    - 一批工具全部返回、进入等待下一轮模型时（`NoteToolResult` 中 `len(pending)==0` 设置 `llmPendingStart`）：iteration=`llmCalls+1`，`ts_us=llmPendingStart`。
    - 这样“等待模型响应”期间就有 running LLM 行；`ensureLLMStartedLocked` 不重复发 start，`endLLMLocked` 发对应 end 并移出 open 表。
  - `tool`：`NoteToolCall` 发 start 并登记 open（`call_id`、`name`、`ts_us`、`status=running`）；`NoteToolResult` 发 end 并移出 open。
  - `tool_exec`：`ToolExecStart(callID)` 记录进行中执行开始并登记 open（含 `call_id`/`name`/`ts_us`）；`ToolExecEnd` 发 end 并移出 open。
  - `approval`：服务端 `approval_request` WS 事件（带 `turn_id`）先创建 provisional 行；最终 `approval` span end 到达后替换。后续可选在审批开始时增加 start 通知。
  - `mcp`：只在完成时产生 end span；运行中不保证出现 MCP 行（本期限制）。
  - `storage`：不推送给 Inspector。
- 取消 / 中断：
  - `Turn.End(status, assistantChars)` 先以同一个 `now` 关闭所有 open span：
    - 活跃 LLM：发 end span，`status = cancelled`（回合 `status=cancelled`）或 `error`；
    - 所有 `pending` 工具：发 `tool` end，`dur = now - toolStart`，`status = cancelled`；
    - 进行中的 `tool_exec`：发 `tool_exec` end，`dur = now - execStart`，`status = cancelled`；
    - 移出 open 表。
  - 这些取消 end span **写入 JSONL 并推送实时事件**，起止时间不超过 `turn.ended_at_us`；随后再发 `turn` summary。
  - `ToolExecEnd` / `NoteToolResult` / `AddApproval` / `AddPolicy` / `AddMCP` / `AddStorage` 在 `t.ended` 后直接返回，迟到回调不会覆盖或重复发出。
  - 前端收到 `done`、`turn` end 或 WS 断开时，把仍为 provisional/running 的行标为 `cancelled` / 未完成（详见 §5.3 的 `done` 等待规则），不再无限转圈。

#### 活跃回合快照（open spans）

- `Turn` 维护 `openSpans map[key]Event`（LLM / tool / tool_exec 的 phase=start 投影）。
- `Runtime`/`TraceHub` 提供 `ActiveTurnSnapshot(sessionID)`，返回：
  - `active_turn: { turn_id, turn, started_at_us, status: "running" } | null`
  - `open_spans: []Event`（schema=2，带 phase=start 的当前快照）
- 新订阅连接在 `trace_subscribed` 响应中直接拿到该快照；断线重连通过它恢复进行中的 LLM/工具行，随后继续接收后续 end 事件（见 §4.3）。

### 3.3 Span 映射

| `kind` | 含义 | Inspector 中的位置 |
|---|---|---|
| `turn` | 回合汇总（`Summary` + 回合元数据） | 顶部统计条；不作为列表行。`TurnTrace.started_at_us/ended_at_us` 直接来自它 |
| `llm` | 一次模型请求 | 列表行 `LLM #N`；阶段 `首字 TTFT = first_us`，`流式生成 = dur_us - first_us` |
| `tool` | 工具端到端调用 | 列表行；显示 `tool.dur_us`（含 pre / 审批等待） |
| `tool_exec` | 工具真实执行阶段 | 折叠进对应 `tool` 行阶段：`执行 = dur_us`；`pre_us` 表示执行前等待窗口 |
| `approval` | 等待审批 | 列表行 `Approval`；按时间窗口归属父 `tool` pre 阶段（后续可选 `call_id` 精确归属） |
| `policy` | 策略评估 | 折叠进父 `tool` 阶段；不作为顶层行 |
| `mcp` | MCP 操作 | 列表行 `kind=mcp` |
| `storage` | 慢存储操作（>=1ms） | 不进入列表，也不通过实时 trace 推送 |
| `compaction` | 上下文压缩计数 | 不展示 |

- `llm` 行的 `target` 由模型名 / 第 N 次调用 / token 用量等已有字段拼接，不虚构提示词摘要。
- 阶段拆解使用 `tool_exec` 的 `dur_us` + `pre_us`，并与时间重叠的 `approval` / `policy` 细分；阶段合计不超过 `tool.dur_us`，多出部分忽略或显示为「调度 / 回传」。
- `tool_exec` 的 `ts_us` 是真实执行开始；`approval` 发生在 `pre` 窗口，不在 `tool_exec` 区间内。

### 3.4 工具参数 / 结果的关联（写入时打标 `turn_id`）

trace 文件不存参数/结果；关联来源：

- **实时**：`tool_call` / `tool_result` 事件统一带 `turn_id` + `tool_call_id`（由 `Runtime.CurrentTurnID()` 提供，telemetry 关闭也有），并继续带 `args` / `content` / `summary` / `is_error`。`App.tsx` 的 `ToolItem` 保存 `turnId`。
- **历史**：`store.Msg` 增加 `TurnID string json:"turn_id,omitempty"`。**在消息写入时打标**：
  - **同会话回合串行**：`RunTurnWithAttachments` 通过每会话 `turnGate`（`sync.Mutex` 或等价的租约）保证同一会话同一时间只有一个活跃回合；Web 端 `sessionSlot.mu` 仍然保留，形成双重保证。若第二个入口尝试开始回合，等待 gate 而不是覆盖当前回合。
  - core 生成 `turn_id` 后调用 `token, err := store.BeginSessionTurn(sessionID, turnID)`；token 是唯一作用域凭证，保存当前 token/turnID。
  - `RoutingStore.AddMessage` 在 `update` 回调的同一把锁内读取当前作用域 token 对应的 `turnID`，写入 `Msg.TurnID` 后追加并落库；消息 ID、压缩、裁剪都在同一存储锁下。
  - `defer store.EndSessionTurn(sessionID, token)` 覆盖正常结束、错误、取消与 panic 路径；`EndSessionTurn` **仅当 token 匹配**时才清理作用域，防止过期结束清理新回合（即使未来放宽并发，也不会误清）。
  - 作用域缺失（回合外系统消息 / 子会话未继承）则 `Msg.TurnID` 为空；子代理若向同一会话写入消息，沿用当前作用域 token（同一回合）。
  - 压缩/裁剪移除本回合工具消息时，剩余消息仍保留自己的 `TurnID`，被移除的调用关联缺失；前端显示「历史已裁剪，无法关联」，不重建、不猜测。
  - `session_cache.go` 的 clone 必须保留 `TurnID`；`GetSessionAPI` 透传 `turn_id`，`history.ts` 写入 `ToolItem.turnId`。
- 前端建立 `Map<"${turnId}:${callId}", ToolItem>`（只收带 `turnId` 的条目）。**禁止全局只按 `call_id` 查找**；多回合相同 `call_id` 不会串数据。
- 老会话历史没有 `turn_id`：不猜测归属，详情参数/结果显示「历史记录缺少回合标识，无法关联」；trace 时间/状态/阶段仍可展示。旧消息回填/迁移不在本期范围。

### 3.5 统计与筛选口径

| 指标 | 来源 | 说明 |
|---|---|---|
| 总耗时 | `TurnTrace.ended_at_us - started_at_us` | 不依赖前端从 summary 推算开始时间 |
| LLM | `TurnSummary.LLMUS`；兜底为 `kind=llm` 的 `dur_us` 之和 | 两口径应一致 |
| 工具 / MCP | `TurnSummary.ToolExecUS + TurnSummary.MCPUS`；兜底为 `tool_exec.dur_us` + `mcp.dur_us` | 只算真实执行时间，不含审批等待 |
| 审批等待 | `TurnSummary.ApprovalUS`；兜底为 `approval.dur_us` 之和 | |
| 失败 | 顶层行中 `status=error` 的数量（`tool` / `mcp` / `approval` / `llm` 都算） | 与「失败」筛选同口径；`ToolErrors` 仅作测试交叉校验 |
| 峰值并发 | `TurnSummary.ToolMaxConcurrent`；兜底按 `tool_exec` 真实执行区间扫描 | 完整且未截断时两者应一致 |

- `tool` 行耗时 = `tool.dur_us`（端到端）；阶段拆解按 §3.3。
- 状态展示优先级：`ongoing === true` 时 UI 显示 running（即使 `status === "unknown"`）；否则显示 `status`（`ok` / `error` / `cancelled` / `unknown`）。
- 筛选：
  - `all`：全部顶层行。
  - `tool`：`kind === 'tool' || kind === 'mcp'`。
  - `failed`：`status === 'error'` 的顶层行。
  - `slow`：`kind !== 'llm' && durationMs >= 1000`，UI 文案固定为「慢工具 >1s」。
  - 搜索：`name`、`target`、`call_id`、`args` 大小写不敏感包含。
- 被截断（`truncated=true`）时顶部统计按可用部分计算并显示「数据不完整」，不得与 summary 的失败数混算。

## 4. 后端设计

### 4.1 会话 trace 查询

在 `telemetry` 包新增只读查询：

```go
type TurnTrace struct {
    TurnID       string       `json:"turn_id"`
    Turn         int64        `json:"turn"`           // 仅展示序号
    StartedAtUS  int64        `json:"started_at_us"`
    EndedAtUS    int64        `json:"ended_at_us"`
    Status       string       `json:"status"`         // ok / error / cancelled / unknown
    Complete     bool         `json:"complete"`       // 是否有 turn end 事件
    Ongoing      bool         `json:"ongoing"`        // 仅运行时提示；文件推导恒为 false
    Legacy       bool         `json:"legacy,omitempty"`
    Truncated    bool         `json:"truncated,omitempty"`      // 本回合 span 超限截断
    DroppedSpans int          `json:"dropped_spans,omitempty"`
    Summary      *TurnSummary `json:"summary,omitempty"`
    Spans        []Event      `json:"spans"`          // 不含 kind=turn，按开始时间升序
}

type SessionTrace struct {
    SessionID      string      `json:"session_id"`
    CaptureEnabled bool        `json:"capture_enabled"` // 当前配置是否开启采集
    Available      bool        `json:"available"`       // trace 文件存在且可读
    ScanTruncated  bool        `json:"scan_truncated,omitempty"` // 反向扫描字节上限截断（会话级）
    Turns          []TurnTrace `json:"turns"`           // 最新回合在前；尾部不完整回合也包含
}
```

规则：

- 过滤 `Session == sessionID`；按 `TurnID` 分组（legacy 见 §3.1）。v1 span 先按 §3.2 归一化并设置 `Legacy`。
- 回合元数据：
  - 有 `turn` 事件：`StartedAtUS = turn.ts_us`，`EndedAtUS = turn.ts_us + turn.dur_us`，`Status = turn.status`，`Complete = true`，`Summary = turn.Summary`。
  - 无 `turn` 事件：`Complete = false`，`Status = "unknown"`，`StartedAtUS` 取该组最小 span 开始时间，`EndedAtUS` 取最大结束时间；**不把文件中的不完整回合推断为 running**。
  - `Ongoing` 仅由 handler 查询活跃 Runtime/TraceHub 的 `active_turn_id` 得到：匹配时 HTTP 响应置 `ongoing=true`（`Status` 仍保持文件事实或 `unknown`；UI 按 §3.5 显示 running）；无活跃 Runtime 时恒为 `false`。
- **反向分块扫描算法**（必须按此边界停止，避免截断最旧回合早期 span）：
  1. 从文件尾部按块（例如 256KB）倒序读取、解析行，只保留 `Session == sessionID` 的事件；其他会话事件直接忽略（交错不影响边界判断）。
  2. 每遇到一个该会话的 `turn` summary 事件，计为一个“已见回合边界”。
  3. 持续向前扫描，遇到第 **`limit + 1`** 个该会话 `turn` summary 时才停止；此前收集到的所有该会话事件都属于最近 `limit` 个完整回合（以及尾部不完整回合）——这样第 `limit` 个（最旧选中）回合在 summary 之前写入的早期 span 也会被收集。
  4. 若文件扫描到开头或达到最大扫描字节仍不足 `limit+1` 个 summary：收集已扫到的全部目标会话事件继续解析；文件头部没有 summary 的旧组作为 `complete=false` 的旧回合保留（标记 legacy/不完整），不丢弃。
  5. 目标会话尾部没有 summary 的不完整回合（新格式按 `turn_id` 分组，legacy 按 turn/time 边界）始终包含在结果中，不占 `limit` 的完整回合计数。
  6. 达到最大扫描字节（例如 32MB）提前停止时设置 `SessionTrace.ScanTruncated=true`，不混入回合级 `TurnTrace.Truncated`。
  7. 解析完成后每回合 spans 按 `ts_us` 升序排列；按 `(path, mtime, size, sessionID, limit)` 做内存 LRU 缓存，文件变化自动失效。
- 单回合 span 截断：
  - 上限默认 2000（不含不输出的 `turn` 事件）。
  - 保留单元与优先级（从高到低）：`llm`；`tool` **与其匹配的 `tool_exec` 成对作为一个工具组**；`approval`；`mcp`；`policy`；`storage`。
  - 按**完整工具组**丢弃：`tool` 与匹配 `tool_exec` 永远一起保留或一起丢弃；先丢 `storage` / `policy`，仍超限时从最旧完整组开始丢，保留最新组；设置 `Truncated=true`、`DroppedSpans=N`。
- `CaptureEnabled` / `Available` 拆分：
  - 查询路径基于 `dataDir` + `telemetry.PathForDataDir(dataDir)`，**不依赖该会话当前是否有活跃 Runtime**；
  - 即使当前关闭采集，只要文件里存在该会话历史 trace，仍返回 `Available=true` 与已有 turns，并带 `CaptureEnabled=false`。
- 会话存在性：查询前校验会话是否存在（`LoadSession` / 存在性检查），已删除/未知会话返回 404。

### 4.2 HTTP API

在 `cmd/majortom/router/router.go` 增加：

```
GET /api/sessions/:id/traces?limit=10
```

响应示例：

```json
{
  "session_id": "s-20261225-ab12",
  "capture_enabled": true,
  "available": true,
  "scan_truncated": false,
  "turns": [
    {
      "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718",
      "turn": 3,
      "started_at_us": 1766660000000000,
      "ended_at_us": 1766660030700000,
      "status": "ok",
      "complete": true,
      "ongoing": false,
      "summary": { "wall_us": 30700000, "llm_us": 17000000, "tool_exec_us": 4750000, "tool_max_concurrent": 2, "approval_us": 1400000, "mcp_us": 1870000 },
      "spans": [
        { "schema": 2, "ts_us": 1766660000000000, "kind": "llm", "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718", "dur_us": 3800000, "first_us": 620000, "status": "ok", "attrs": { "iteration": 1, "prompt_tokens": 4200, "completion_tokens": 146 } },
        { "schema": 2, "ts_us": 1766660003900000, "kind": "tool", "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718", "call_id": "call_1", "name": "Read", "dur_us": 42000, "status": "ok" },
        { "schema": 2, "ts_us": 1766660003930000, "kind": "tool_exec", "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718", "call_id": "call_1", "name": "Read", "dur_us": 38000, "pre_us": 4000, "status": "ok" }
      ]
    }
  ]
}
```

- 直接复用 `telemetry.Event` 的 JSON 字段（新增 `schema` / `turn_id`），不另造 span schema。
- 响应通过 `agent` facade 暴露；handler 不直接拼 trace 文件路径。
- 按 `dev-map` 规则：修改 router、新增 handler（如 `cmd/majortom/handler/agent_traces.go`）、补 `router_test.go`、更新 `README.md` 路由列表。

### 4.3 实时 trace 推送（WebSocket）

#### 连接级广播订阅（无 per-turn 路由表）

- Web 端在 WS 连接建立并收到 `ready` 后发送 `{"type":"subscribe_trace"}`；服务端回复：
  ```json
  {
    "type": "trace_subscribed",
    "session_id": "...",
    "epoch": "3f2a9c1d5e7b4a60",
    "active_turn": { "turn_id": "8f4c...0718", "turn": 3, "started_at_us": 1766660000000000, "status": "running" },
    "open_spans": [ /* schema=2 phase=start 快照；无活跃回合时为空数组 */ ]
  }
  ```
- 订阅绑定该 WebSocket 连接与会话，**跨多个回合持续存在**；只有连接断开或显式 `{"type":"unsubscribe_trace"}` 才移除；`runTurn` 结束**不**注销连接订阅。
- **同一会话的所有订阅连接都接收该会话的所有回合事件**（包括其他连接发起的回合）；不再按“发起连接”路由，也不需要 `RunOptions.Initiator`。TUI 不发送 `subscribe_trace`，仍不会收到任何 trace / `turn_started` 流量。
- 每次订阅生成随机 `epoch`；重连/重新订阅得到新 `epoch`。前端收到 `trace_subscribed` 后重置 `lastSeq=0`，并**强制调用一次 HTTP `fetchSessionTraces`** 补齐持久数据；同时使用 `active_turn` + `open_spans` 恢复进行中的行。
- 重连/新订阅不依赖旧 `lastSeq`；进行中回合的后续 end 事件自然广播到新订阅连接（无需路由接管）。
- `TraceHub` 只维护该会话的订阅者集合（多连接互不覆盖）；`Recorder` 的单一 sink 指向 `TraceHub`，Hub 再扇出到所有订阅者。
- `ready` 增加可选 `active_turn_id`；`done` 增加 `turn_id` 与 `status/error`；`approval_request` / `question_request` 增加 `turn_id`（来自 core `Runtime.CurrentTurnID()`，telemetry 关闭时同样有值）。

#### 单有序队列 + 保序 `seq`

- 每个 `traceSubscriber` 只有一个 FIFO `outbox`（容量例如 256 条），**没有独立 summary 优先队列**。
- `TraceHub` 在入队前为每条 trace 通道消息分配单调递增 `seq`（每个 `epoch` 从 1 开始，跨回合连续，直到连接断开）：
  - 普通消息（`turn_started`、普通 start/end span）：若 outbox 满则丢弃此消息（其已分配的 seq 形成缺口）；
  - `turn` summary 消息：若 outbox 满，**驱逐最旧的一条未发送普通消息**腾出位置，再把 summary 追加到队尾；被驱逐消息的 seq 同样形成缺口。summary 自带 seq，仍严格排在它之前已入队消息之后、之后消息之前。
- Writer goroutine 严格按 FIFO 顺序取出并发送；发送顺序中的 `seq` 单调递增，**不会乱序**；丢失只表现为 seq 缺口。
- `wsClient.send` 使用写期限（例如 5s 写超时）；写失败/超时关闭该订阅并清理，不阻塞回合收尾；`runTurn` 结束不等待网络写入。
- 前端在同一 `epoch` 下检测 `seq !== lastSeq + 1` 认为有缺口，触发一次 HTTP `fetchSessionTraces` 刷新（去重合并）；新 `epoch` 同样强制刷新。正常 `done` 且无缺口时不扫描 trace 文件。
- 注销：`traceSubscriber` 持有 `done chan struct{}`、`sync.Once`、`atomic.Bool active`；注销关闭 `done`，不关闭可能仍有并发发送者的 outbox channel；dispatcher/writer 通过 `done` 退出。

#### 消息格式

```json
{
  "type": "trace",
  "epoch": "3f2a9c1d5e7b4a60",
  "seq": 12,
  "phase": "start",
  "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718",
  "span": {
    "schema": 2,
    "ts_us": 1766660003900000,
    "kind": "tool",
    "name": "Read",
    "call_id": "call_1",
    "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718",
    "status": "running"
  }
}
```

- `turn_started` 也通过同一 outbox 发送并占用 `seq`：
  ```json
  { "type": "turn_started", "epoch": "...", "seq": 1, "session_id": "...", "turn_id": "8f4c...0718", "turn": 3, "started_at_us": 1766660000000000 }
  ```
  这样它与同回合的 `trace` 消息保持发送顺序。
- `phase=end` 的 `span` 与最终 `telemetry.Event` 完全一致（带 `schema: 2`）；`phase=start` 只推送且登记 open 表。
- `turn` summary：`type="trace"`, `phase="end"`, `span.kind="turn"`, `span.summary=...`，使用同一 outbox/seq。
- `tool_call` / `tool_result` / `approval_request` / `question_request` 仍走现有事件通道（不占 trace seq），但全部带 `turn_id`；前端合并规则见 §5.3。
- 服务端默认只推送 Inspector 需要的 kind：`llm` / `tool` / `tool_exec` / `approval` / `policy` / `mcp` / `turn`；**不推送 `storage`**。

#### 观察者分发与并发

- `Recorder`/`Turn` 只把待分发事件写入 Runtime 的内部非阻塞队列（或复制后交给独立 dispatcher goroutine），**不在 `Turn.mu` 持锁时执行外部订阅回调**。
- Dispatcher 调用 `TraceHub.Dispatch(phase, event)`；Hub 按会话订阅者集合逐个原子分配 `seq` 并投递到各自 outbox；队列满只丢普通 span / 驱逐最旧普通消息，不阻塞 agent。
- `Turn` 生成 `turn_id` 由 core 负责（§3.1），`TraceHub` 只消费；telemetry 关闭时 Hub 仍可广播 `turn_started` 与快照（open_spans 为空）。

### 4.4 并发、错误与保留策略

- 每会话运行时已有独立 `Recorder`（同一文件），`Session` 字段区分会话；查询层必须按 `Session + TurnID` 过滤。
- 多连接共享同一会话：所有订阅连接都收到该会话 trace；非订阅连接（如 TUI）不收。
- 回合中断：`Turn.End` 关闭未完成 span 并标记 `cancelled`（写入 JSONL）；查询与前端可见。
- trace 文件不存在 / 无该会话数据：`Available=false, turns=[]`；当前关闭采集但存在历史数据：返回历史数据 + `CaptureEnabled=false`。
- **删除会话不清理 trace 文件**：`DELETE /api/sessions/:id` 只删除会话存储；`GET /api/sessions/:id/traces` 先校验会话存在，不存在返回 404。物理清理 / 按会话逻辑删除标记 / 轮转留作后续保留策略；trace 可能包含工具名/路径，发布前检查保留策略。
- trace 查询成本由反向扫描 + 缓存 + 字节/turn/span 上限控制。

## 5. 前端设计

### 5.1 模块划分

```
frontend/src/inspector/
  types.ts             TraceSpan / TurnTrace / InspectorRow / Dock 类型
  breakpoints.ts       布局断点常量 + layoutMode / overlayMode / bottomDetailMode 纯函数
  model.ts             纯函数：span → 行模型、live 合并、阶段拆解、统计、筛选、搜索
  format.ts            时长 / 字节 / 百分比格式化（可复用 usageFormat / toolFormat）
  prefs.ts             停靠/尺寸/打开状态持久化 + clamp 纯函数
  useInspector.ts      数据流 hook：历史 fetch + WS trace 增量 + epoch/seq 缺口检测 + 重置
  InspectorPanel.tsx   抽屉外壳：标题、统计、工具栏、列表/详情切换
  InspectorList.tsx    调用列表 + 行内瀑布
  InspectorDetail.tsx  概览 / 参数 / 结果
  InspectorResizer.tsx 分隔把柄（拖拽 / 键盘 / 双击复位 / aria 值 / ResizeObserver）
  inspector.css        Inspector 样式（复用 styles.css 设计令牌）
```

需要改动的现有文件：

- `frontend/src/types.ts`：`TraceSpan`、`TurnTrace`、`RawMsg.turn_id`、`ToolItem.turnId` 等。
- `frontend/src/api.ts`：`fetchSessionTraces(id, limit?)`、`SessionTrace` 响应类型；沿用 `jsonOrThrow`。
- `frontend/src/history.ts`：从 `RawMsg` 读取 `turn_id` 写入 `ToolItem.turnId`。
- `frontend/src/App.tsx`：
  - 标题栏增加 Inspector 开关按钮。
  - WS `ready` 后发送 `subscribe_trace`；处理 `trace_subscribed`（epoch、active_turn、open_spans）、`turn_started`、`trace`、`done`、`approval_request`/`question_request` 的 `turn_id`；重连强制 HTTP 刷新。
  - 独立维护工具索引 / Inspector 数据状态，避免与流式文本耦合。
  - 维护停靠位置、尺寸、打开状态与布局包装 `agent-content`。
- `frontend/src/styles.css` 或 `inspector.css`：布局容器、模式 class、把柄。
- `docs/internals/testing.md`、`docs/dev-map.md`（新增 wire 字段/模块时）。

### 5.2 纯函数模型

`frontend/src/inspector/model.ts` 不依赖 React DOM。

核心结构：

```ts
export interface TurnMeta {
  turnId: string
  turn?: number
  startedAtUs: number
  endedAtUs?: number
  status: 'ok' | 'error' | 'cancelled' | 'unknown'
  complete: boolean
  ongoing?: boolean       // 仅运行时提示
  truncated?: boolean
  droppedSpans?: number
  legacy?: boolean
}

export interface InspectorSpan {
  schema?: number
  ts_us: number
  kind: 'llm' | 'tool' | 'approval' | 'mcp' | 'tool_exec' | 'policy' | 'storage' | 'turn'
  name?: string
  turn_id?: string
  turn?: number
  call_id?: string
  dur_us?: number
  first_us?: number
  pre_us?: number
  status?: string
  bytes?: number
  attrs?: Record<string, unknown>
}

export interface InspectorRow {
  id: string                  // `${turnId}:${kind}:${callId || iteration/ts}`
  turnId: string
  kind: 'llm' | 'tool' | 'approval' | 'mcp'
  name: string
  target: string
  targetKind?: 'file' | 'dir'
  startMs: number
  durationMs: number
  sizeLabel: string
  status: 'ok' | 'error' | 'running' | 'cancelled'
  provisional?: boolean
  callId?: string
  args?: string
  content?: string
  phases: { label: string; ms: number; tone: string }[]
  tokens?: { prompt?: number; completion?: number; cached?: number }
}
```

函数职责：

1. `buildInspectorModel({ turn, spans, toolIndex, liveState })`：
   - `t0 = turn.startedAtUs`；`totalUs = turn.endedAtUs ? endedAtUs - startedAtUs : max(spanEnd, now) - t0`；不从 `TurnSummary` 推算开始时间。
   - 顶层行只来自 `llm` / `tool` / `approval` / `mcp`；`tool_exec` / `policy` / `storage` / `turn` 折叠或忽略。
   - 合并 live（同一 `(turnId, kind, callId/iteration)` 以 end 为准）：
     - 工具行：`tool_call` 立即创建 provisional running 行；`tool_result` 更新；`tool` span end 到达后校准时间/状态并去掉 provisional；turn 结束仍无 end 则标 `cancelled`。
     - LLM 行：由 `llm` phase=start 创建 running 行（含回合开始/工具结束后的等待模型阶段）；end 校准；快照 `open_spans` 可恢复。
     - 审批行：`approval_request`（带 `turn_id`）创建 provisional 行（客户端时间起算，不受服务端 span 时间不变量约束）；`approval` span end 替换。
   - 严格按 `turn_id` 隔离；行 key 稳定。
   - 阶段拆解按 §3.3：`tool_exec.ts_us/dur_us` 为真实执行区间，`pre_us` 为前置窗口；legacy 已在查询层归一化，前端不重复处理。
   - 失败数由 rows 的 `status=error` 计数；峰值并发用 `tool_exec` 区间。
   - 状态显示优先级：`turn.ongoing ? 'running' : turn.status`（`ongoing` 覆盖 `unknown`）。
   - 返回 `{ rows, stats, timelineTotalMs, truncated, legacy }`。
2. `mergeTraceMessage(state, msg)`：按 `(epoch, seq)` 记录；同 `(turn_id, kind, call_id, iteration, ts_us)` 幂等合并；`start` 不覆盖已到的 `end`；统计 `expectedSeq + 1 !== seq` 为缺口。接收 `turn_started` 同样读取其 `seq`。
3. `mergeTurnMeta`（到达顺序规则）：
   - 任何携带 `turn_id` 的事件（`trace` span、`tool_call`、`tool_result`、`approval_request`、`done`）在缺少回合元数据时**隐式创建** `TurnMeta`，`startedAtUs` 取事件时间（客户端时间仅作临时值）；
   - `turn_started` 到达时只补充/确认 `turn` 序号与权威 `startedAtUs`，**不覆盖已有 spans/rows，不重置选中态**；`trace_subscribed.active_turn` 快照同理，若已有同回合数据则合并。
   - 乱序测试必须覆盖 `trace span / tool_call` 先于 `turn_started` 到达。
4. `mergeHistoryAndLive(...)`：按 `(turnId, kind, callId)` 合并；禁止只按 `call_id`。
5. `filterInspectorRows(rows, filter, query)` 按 §3.5；`slow` 文案固定「慢工具 >1s」。
6. `clampInspectorSize`、`parsePrefs` / `serializePrefs`、`layoutMode(contentWidth)` / `overlayMode` / `bottomDetailMode` 全部纯函数并与 CSS class 映射共享。

### 5.3 状态与数据流

- `useInspector(sessionId, toolIndex, ...)` 维护：
  - `epoch`、`lastSeq`、`needsRefresh`、`turnId`、`turnMeta`、`spans`、`openSpans`、`liveState`、`loading/error/captureEnabled/available`。
  - 工具索引独立于 `timeline`：`App.tsx` 仅在 `tool_call` / `tool_result` 和 `mapHistory` 时更新 `Map<"${turnId}:${callId}", ToolItem>`；`assistant_delta` 只更新消息文本，不触发 Inspector 重算。
  - trace 事件通过 `requestAnimationFrame` / 微任务合并为一次状态提交；列表行 `React.memo` + 稳定 key。
- 连接 / 重连（每次 WebSocket `ready`）：
  1. 发送 `subscribe_trace`；
  2. 收到 `trace_subscribed`：设置新 `epoch`、`lastSeq=0`；若带 `active_turn` / `open_spans`，按 §5.2 规则建立/合并 running 行；然后执行一次 `fetchSessionTraces(sessionId)` 刷新持久 trace，并用 `fetchHistory` 刷新工具索引；两者去重合并。
  3. 历史工具索引用 `RawMsg.turn_id`；缺少 `turn_id` 的条目显示无法关联提示。
- 实时：
  - `turn_started`（走 trace 通道带 seq）：补充回合元数据；若事件先到已隐式建立的回合则合并。
  - `trace` (start/end)：合并；同一 `epoch` 下 `seq` 缺口立即设置 `needsRefresh` 并触发一次防抖 HTTP 刷新；新 `epoch` 也在订阅后刷新。
  - `tool_call` / `tool_result` → 更新工具索引 + 临时行；`approval_request` / `question_request` 自带 `turn_id`，直接关联，不猜测 active turn。
  - `done`（带 `turn_id`）：记录 `doneReceived=true`，**不立刻取消**仍在 running 的行；等待对应 `turn` end summary（trace 通道）到达后完成校准：
    - 若收到 summary：按 summary 结算（正常/错误/取消）；
    - 若 500ms 内未收到 summary 或检测到 seq 缺口：触发一次 HTTP 刷新；刷新后仍无 summary 则把该回合 running 行标为 `cancelled` / 未完成；
    - WS 断开时立即把 running 行标为未完成，重连后按上面的 `ready` 流程刷新/快照恢复。
- 历史 / 多回合：本期默认展示最新一轮（HTTP 返回的 active turn 或首个完整/不完整回合）；`Turn 3` chip 后续可扩展回合切换；legacy 回合显示提示；无 `turn_id` 的历史消息不做跨回合关联。
- telemetry 状态：
  - `capture_enabled=false` 且 `available=true`：展示历史 trace + 顶部提示「当前未开启采集（历史数据）」；实时阶段仍可用 `turn_started` + `tool_call`/`approval_request` 展示 provisional 行；
  - `available=false`：空态；若 `capture_enabled=false` 提示如何开启；
  - 读取错误：错误文案 + 重试按钮，不影响对话。

### 5.4 页面布局、停靠与拖拽

将 `.agent-main` 改为：

```tsx
<main className="agent-main">
  <header className="agent-titlebar">
    ...
    <button className="icon-btn" aria-pressed={inspectorOpen} title="工具调用检查器" onClick={...}>
      <Activity />
    </button>
  </header>
  <div className={`agent-content layout-${layoutMode}${...}`} ref={contentRef}>
    <div className="agent-chat">{/* 现有 messages / pending / composer */}</div>
    {inspectorOpen && (
      <>
        <InspectorResizer ... />
        <InspectorPanel ... />
      </>
    )}
  </div>
</main>
```

CSS 与 JS 分工：

- CSS 负责视觉与由 class 决定的最终布局；**断点判定与 clamp 全部由 JS `ResizeObserver` 完成**；`breakpoints.ts` 是唯一常量来源，CSS 不写 `@container` 阈值。
- `.agent-content { position: relative; display: flex; flex: 1 1 auto; min-width: 0; min-height: 0; }`
- 右侧停靠：`flex-direction: row`；`.agent-chat { flex: 1 1 auto; min-width: 0; min-height: 0; display: flex; flex-direction: column; }`；Inspector `flex: 0 0 auto; width: var(--inspector-size, clamp(560px, 48cqw, 700px));`
- 底部停靠：`flex-direction: column`；Inspector `height: var(--inspector-size, clamp(300px, 42%, 420px))`；`layout-wide` 下内部左右两栏；`layout-medium`/`layout-narrow` 下列表全宽、详情在 Inspector 内替换列表（`bottomDetailMode=sheet`）。
- 浮层（`layout-medium` 右侧）：Inspector `position: absolute; top: 0; right: 0; bottom: 0;` 且相对 `.agent-content`；隐藏把柄。
- 窄屏（`layout-narrow`）：Inspector 全高 sheet `position: absolute; inset: 0;`，隐藏停靠切换按钮和把柄。
- 把柄 6px：拖拽写 `--inspector-size` + `aria-valuenow`，松手提交状态并持久化；键盘方向键 16px 并立即持久化；双击复位并删除持久化尺寸。
- 持久化 key：
  - `majortom_inspector_open`
  - `majortom_inspector_dock` = `right | bottom`
  - `majortom_inspector_right_width`
  - `majortom_inspector_bottom_height`

### 5.5 组件复用与样式口径

- 复用 `FileIcon` / `FolderIcon`、`describeToolStep` / `summarizeToolArgs` / `describeResult` / `formatBytes`。
- 复用 `ToolContentView` 的 JSON 高亮 / 文本渲染思路：提取可复用 `JsonBlock` 或给 `ToolArgsView` / `ToolResultView` 增加紧凑模式。
- UI 图标使用 Lucide 线性描边（`Activity`、`PanelRight`、`PanelBottom`、`Search`、`Copy`、`Check`、`CircleAlert`、`LoaderCircle`、`X`），2px 线宽、圆角、`currentColor`、无填充。
- 状态颜色与布局使用 `styles.css` CSS 变量，支持深浅主题；文案中文，不出现 `Network` 等术语。

### 5.6 可访问性与交互细节

- 列表行可聚焦按钮（Enter/Space 选中）、`aria-selected`；选中行保持焦点。
- 详情标签页 `role="tablist"` / `role="tab"` / `aria-selected`。
- 复制按钮复制当前标签内容，短暂「已复制」提示，`aria-live` 宣告。
- 把柄 `role="separator"`、`aria-orientation`、`aria-label`、**`aria-valuemin` / `aria-valuemax` / `aria-valuenow` 必选**；键盘调整后立即更新并持久化。
- 空状态区分：无数据 / 当前未开启采集但有历史 / 采集关闭且无数据 / 搜索无结果 / 旧格式无法关联 / 历史已裁剪无法关联。
- 列表更新保持用户滚动位置；无选中且列表非空时默认选中第一行。
- 底部 `sheet` 模式详情带返回按钮，关闭详情后焦点回到原行。

## 6. 测试计划

### Go

- **时钟与时间不变量**：
  - `Recorder`/`Turn` 注入可控时钟；表驱动断言所有服务端 span `end == ts_us + dur_us`、`tool_exec.ts_us == 执行开始`、`pre_us` 不计入执行区间、`AddApproval/AddPolicy/AddMCP/AddStorage` start 正确、所有端 <= turn end。
  - schema v2 自动写入；legacy v1 fixture 查询归一化正确（`tool_exec` +pre、approval/policy/mcp/storage -dur）且标记 `legacy`。
- **turn 身份与所有权**：
  - core 生成的 `turn_id` 为 32 位 hex；跨重启/重建 Runtime 唯一；查询不按 `turn` 序号分组。
  - telemetry 关闭时：core 仍生成 `turn_id`，`Msg.TurnID` 打标，`turn_started`/`ready.active_turn_id`/`done.turn_id`/`approval_request.turn_id` 正常。
  - 同会话并发 `RunTurn`：turn gate 串行；`BeginSessionTurn` 令牌配对；过期 `EndSessionTurn(token)` 不会清理新作用域；子代理同会话写入继承 token。
- **实时生命周期与竞态（`-race`）**：
  - LLM 在回合开始和等待下一轮响应时立即发 start；首字到达不重复 start；end 校准。
  - 取消/中断：`Turn.End` 关闭活跃 LLM、pending 工具、进行中 tool_exec，cancelled end span 写入 JSONL 且 `end <= turn.end`；`t.ended` 后迟到回调不发事件/不覆盖。
  - `turn_started` 通过 trace outbox 发送并占用 seq；消息顺序严格 FIFO；`seq` 在入队前分配，普通队列满丢弃产生缺口；summary 入队驱逐最旧未发送普通消息后仍在队尾，发送顺序无乱序。
  - 订阅：`subscribe_trace` 前无 trace；同一连接连续两个回合都收到 trace；同会话两个订阅连接都收到该会话回合事件（广播）；连接断开后安全注销、不向关闭 channel 发送；订阅持久跨回合。
  - 活跃回合快照：订阅时 `trace_subscribed` 返回 `active_turn` + `open_spans`；LLM 等待期间/工具执行中断线重连后 running 行恢复且继续收到后续 end 事件。
  - 慢连接写超时有界，不阻塞 runTurn 收尾。
- **历史消息 `turn_id` 写入**：
  - `BeginSessionTurn` 返回 token，`AddMessage` 在写入锁内打标 `Msg.TurnID`；正常/错误/取消/panic 路径均结束作用域；回合内连续写入不覆盖；压缩/裁剪后剩余消息保留 `TurnID`，被删调用关联缺失；缓存 clone 保留 TurnID。
- **trace 查询**：
  - 反向分块扫描与全量读取一致；多会话事件交错 fixture；最旧选中回合的早期 span 不被截断（见到第 `limit+1` 个 summary 才停）；尾部不完整回合总是返回；文件头无 summary 组保留。
  - `ongoing` 仅由 Runtime active 提示；`scan_truncated` 与 `turn.truncated` 独立；空文件 / 无文件 / 当前关闭采集但有历史 / 读取错误 / 缓存失效。
  - span 截断按优先级和完整工具组（`tool+tool_exec` 成对）保留/丢弃，`dropped_spans` 正确。
- **HTTP / WS 集成**：
  - `GET /api/sessions/:id/traces` 结构、404 会话不存在、limit 边界、关闭采集仍能读旧数据。
  - fake LLM + 工具调用：`trace` start/end、`turn_started`、summary；`tool_call`/`tool_result` 带 `turn_id`；`tool_exec` 时间语义；取消回合历史可查询。
  - 真实契约样例：落库会话 + trace fixture，验证 `(turn_id, call_id)` 与历史 `ToolItem` 关联；多回合同 call_id 不串。
- 遵循 `docs/internals/testing.md`：无真实网络/LLM；router 层覆盖 handler。

### 前端

- 纯函数（vitest 无 DOM）：
  - span → row、`tool_exec` + `approval` + `policy` 阶段拆解、LLM TTFT、tool 行总时长、legacy 提示。
  - live provisional 与 trace end 合并（start 不覆盖 end、取消、超时未完成、rAF 合并输入）。
  - 到达顺序乱序：span / `tool_call` 先于 `turn_started` 到达时隐式建回合，后到 `turn_started` 不覆盖已有行；`ongoing` 覆盖 `unknown` 的状态显示。
  - 按 `(turn_id, call_id)` join 工具索引；多回合同 call_id 不串；历史无 `turn_id` 不关联；压缩缺关联提示。
  - 统计口径（失败行计数与筛选一致、summary 与兜底一致、并发按 tool_exec、slow 排除 LLM）。
  - `mergeTraceMessage` 单队列 seq 缺口检测（入队丢弃/驱逐也产生缺口）；`trace_subscribed` 快照合并；`layoutMode` / `overlayMode` / `bottomDetailMode`；`clampInspectorSize`；prefs 解析容错。
  - 固定契约样例：历史 `ToolItem` + `TraceSpan` 关联。
- 交互测试（新增 DOM 环境）：
  - 引入 `happy-dom` 作为 devDependency，对交互测试文件使用 `// @vitest-environment happy-dom`；集中提供 `setPointerCapture` / `ResizeObserver` / `matchMedia` mock。
  - 覆盖把柄 pointerdown/move/up、pointer capture、键盘方向键、`aria-valuemin/max/now`、双击复位、localStorage 持久化、`ResizeObserver` 触发重新 clamp、侧边栏折叠后容器变窄切换 `layoutMode` / 浮层 / sheet。
  - 组件 smoke（`renderToString`）：标题 / 统计 / 行 / 详情标签、空态、running/cancelled/truncated/legacy 提示。
- 更新 `docs/internals/testing.md` 的 Frontend 测试表；手工验收清单：
  - 右侧/底部停靠切换、拖拽、双击、键盘、容器 resize、侧边栏折叠、medium 底部详情 sheet、narrow 全高 sheet、移动端虚拟键盘。
  - 实时回合：`turn_started`、等待模型响应 LLM 行、并发工具、审批等待、失败工具、MCP、中断/取消、断线重连恢复进行中行。
  - 历史会话：多回合隔离、`turn_id` 关联、压缩导致缺失、legacy 归一化提示、telemetry 关闭但存在历史数据、深浅主题、搜索筛选、重连补齐、seq 缺口刷新。

## 7. 实施阶段

### Phase 0：后端契约与数据通道（先冻结 API/WS）

1. **core 回合所有权**：
   - `turnGate` 串行同会话回合；core 生成 32 位 hex `turn_id`，维护 `currentTurnID/startedAt/ordinal`（与 telemetry 开关解耦）。
   - `store.BeginSessionTurn` 返回 token；`EndSessionTurn(sessionID, token)` 配对清理；`Msg.TurnID` 写入时打标；clone 保留。
2. **telemetry**：
   - `NewTurn` 接收外部 `turn_id`；新增 `schema` 版本；修正所有 span 开始时间与 `ToolExecEnd` 语义；`ended` 检查；取消关闭 open span（LLM/pending tools/tool_exec）并落盘；open 表与快照。
   - 可注入时钟；start/end 分发与非阻塞队列。
3. **TraceHub / WS**：
   - 连接级订阅（`subscribe_trace`/`trace_subscribed`/`unsubscribe_trace`），同会话广播，多订阅者；`epoch`；单有序 outbox + seq 入队前分配 + summary 驱逐保序入队；写超时；安全注销；活跃快照。
   - `turn_started` 走 trace outbox；`ready.active_turn_id`、`done.turn_id`、`approval_request`/`question_request.turn_id`、`tool_call`/`tool_result.turn_id`。
4. **HTTP 查询**：
   - `TurnTrace` 自包含元数据、`ongoing` 运行时提示、`legacy` 归一化、反向分块扫描（第 `limit+1` summary 停止 + 尾部不完整回合）、缓存、`scan_truncated`、完整工具组截断。
   - `GET /api/sessions/:id/traces` 校验会话存在，补 router 测试与 README 路由列表。
5. 完成 §6 Go 测试（含 `-race`、legacy fixture、乱序/重连/并发/关闭 telemetry/契约样例）后冻结契约，再进入前端。

### Phase 1：前端模型与 Inspector UI

1. `frontend/src/inspector/` 类型、`api.ts`、`breakpoints.ts`、`prefs.ts`、`model.ts` 与纯函数测试。
2. `InspectorPanel` / `InspectorList` / `InspectorDetail`、筛选搜索、复制、空态/截断/legacy/无法关联提示。
3. 独立工具索引 + `useInspector`（`subscribe_trace`、epoch/seq 缺口、`turn_started`、快照、重连刷新、done 等待）；`history.ts` 保留 `turnId`；组件 smoke 与契约样例测试。

### Phase 2：布局、停靠与拖拽

1. 重构 `App.tsx` 为 `agent-content` + `agent-chat`；标题栏开关；JS `ResizeObserver` 布局模式。
2. 实现右侧/底部布局、medium 底部详情 sheet、narrow 全高 sheet、浮层、把柄拖拽/键盘/双击/持久化/aria 值。
3. 引入 `happy-dom` 交互测试与 mock；覆盖拖拽、resize、侧边栏折叠、断点组合。
4. 手动验收（§6）。

### Phase 3：完善与可选项

- 多回合切换（Turn 下拉；API/`turn_id` 已支持）。
- 大量行虚拟滚动 / 分帧渲染。
- `approval` / `policy` / `mcp` 增加可选 `call_id` 精确归属；MCP 实时 start。
- trace 保留策略：按会话逻辑删除标记、定期 compaction/轮转、清理已删除会话。
- 旧消息 `turn_id` 回填迁移（可选）。

## 8. 风险与开放问题

| 风险 / 问题 | 影响 | 应对 |
|---|---|---|
| telemetry 关闭 | 无 trace span | core 仍生成 `turn_id` 与 `turn_started`；历史打标/事件字段正常；UI 显示 provisional 行 + 历史可用性状态 |
| 旧格式 trace | 旧 `tool_exec` 语义与 turn 号冲突 | 查询层归一化 v1 时间语义 + legacy 标记；旧分组仅尽力兼容并提示 |
| 旧会话历史无 `turn_id` | 参数/结果无法关联 | 新回合写入时打标；旧历史显示无法关联；回填迁移留 Phase 3 |
| 取消/中断路径 | 工具无 `tool_result`、行卡 running | `Turn.End` 关闭 open span 为 cancelled 并落盘；前端 done/断开兜底；`-race` 测试 |
| 观察者/发送竞态 | 关闭 channel panic、慢连接阻塞收尾 | 连接级广播订阅；`done` + `sync.Once`、不关闭在用 channel；写超时；非阻塞 outbox |
| 队列满 / 丢帧 | summary 或普通 span 丢失 | 单有序 outbox + seq 入队前分配；summary 驱逐最旧普通消息保证入队；缺口触发 HTTP 刷新 |
| 重连期间进行中回合 | start-only span 不在文件 | `trace_subscribed` 返回 `active_turn` + `open_spans` 快照；后续 end 广播到新订阅者 |
| 同会话并发回合 | `BeginSessionTurn` 作用域覆盖 | core `turnGate` 串行 + token 配对 `EndSessionTurn`；测试覆盖 |
| `approval`/`policy`/`mcp` 无 `call_id` | 阶段归属依赖时间区间 | 父 `tool` pre 窗口 + 时间包含；后续扩展可选 `call_id`；MCP 实时行不保证 |
| trace 文件只追加 / 删除会话残留 | 文件增长、旧 trace 物理残留 | 查询校验会话存在返回 404；反向扫描/缓存/上限；发布前检查保留策略；后续清理/轮转 |
| 大 trace 扫描/截断 | 查询慢、阶段缺失 | 反向分块扫描（第 `limit+1` summary 停止）+ 扫描字节上限 + 缓存；完整工具组截断并显式标记；`scan_truncated` 单独标记 |
| 历史压缩/裁剪 | 工具消息丢失无法关联 | 写入时打标保留；缺失时显示「历史已裁剪，无法关联」 |
| 前端流式更新频繁 | 每个 token 重算 Inspector | 独立工具索引、rAF 合并 trace 更新、`React.memo`、拖拽只改 CSS 变量 |
| 到达顺序乱序 | 先到 span/tool_call 后到 turn_started | 隐式建回合；turn_started 只补充不覆盖；done 等待 summary + 有界兜底 |
| 布局/响应式 | 浮层定位错、侧边栏折叠未 clamp、窄屏溢出 | `.agent-content` position relative；JS `ResizeObserver` 唯一断点来源；class 驱动布局；`dvh` |
| 失败/慢筛选口径 | summary `ToolErrors` 与行不一致 | 失败数由行计算；summary 仅交叉校验；慢筛选固定「慢工具 >1s」 |
| 测试环境 | happy-dom 不完整支持 pointer capture/ResizeObserver | 集中 mock/替代实现；纯函数 reducer 覆盖核心逻辑；浏览器手工验收 |
| 历史多回合 | 本期只展示最新回合 | API 预留 turns/turn_id；多回合切换 Phase 3 |

## 9. 附录：前端时间轴换算

- `t0 = turn.startedAtUs`（来自 `TurnTrace` / `turn_started` / `trace_subscribed.active_turn`，不自算）。
- `totalUs = turn.endedAtUs - turn.startedAtUs`；进行中回合 `endedAtUs` 缺失时用 `max(spanEnd, now) - t0`，结束后以 `TurnTrace` 为准。
- 行偏移 `leftPct = (span.ts_us - t0) / totalUs * 100`，宽度 `widthPct = max(最小可见宽度, span.dur_us / totalUs * 100)`，钳制到 `[0, 100]`。
- 新增 span 到达时重新计算 `totalUs`；负宽度/越界钳制。
- `turn.ts_us` 是回合开始，`turn.dur_us` 是 wall time；`TurnTrace.started_at_us/ended_at_us` 与之对应。

示例（简化）：

```json
{
  "session_id": "s-1",
  "capture_enabled": true,
  "available": true,
  "scan_truncated": false,
  "turns": [
    {
      "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718",
      "turn": 3,
      "started_at_us": 1766660000000000,
      "ended_at_us": 1766660030700000,
      "status": "ok",
      "complete": true,
      "ongoing": false,
      "summary": {
        "wall_us": 30700000,
        "llm_us": 17000000,
        "tool_exec_us": 4750000,
        "tool_pre_exec_us": 1630000,
        "tool_max_concurrent": 2,
        "approval_us": 1400000,
        "mcp_us": 1870000
      },
      "spans": [
        {
          "schema": 2,
          "ts_us": 1766660000000000,
          "kind": "llm",
          "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718",
          "dur_us": 3800000,
          "first_us": 620000,
          "status": "ok",
          "attrs": { "iteration": 1, "prompt_tokens": 4200, "completion_tokens": 146 }
        },
        {
          "schema": 2,
          "ts_us": 1766660003900000,
          "kind": "tool",
          "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718",
          "call_id": "call_1",
          "name": "Read",
          "dur_us": 42000,
          "status": "ok"
        },
        {
          "schema": 2,
          "ts_us": 1766660003930000,
          "kind": "tool_exec",
          "turn_id": "8f4c2a1b9d3e4f60a1b2c3d4e5f60718",
          "call_id": "call_1",
          "name": "Read",
          "dur_us": 38000,
          "pre_us": 4000,
          "status": "ok"
        }
      ]
    }
  ]
}
```

> 该 JSON 为设计示例，具体字段序列化以 `telemetry.Event` / `TurnSummary` 的 json tag 为准；工具参数与 `content` 由前端按 `(turn_id, call_id)` 从对应会话 `ToolItem` 补充。
