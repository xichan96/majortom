# majortom 优化设计：对照 deepseek-harness 的借鉴点与待办

- Status: Draft（评估已定，待开工）
- Date: 2026-12-31
- 参照：`/Users/talentc/code/ai/deepseek-harness`
- 依赖框架：`github.com/xichan96/cortex v1.75.15`（**允许修改**）

> 本文是评估结论与落地设计的唯一事实来源。只读评估阶段未改任何代码。
> 路径约定：mjt 路径相对本仓库根；cortex 路径相对 cortex 仓库根。

## 0. 结论摘要

harness 的机制大多是**窄接口、可选挂载**：索引、策略、提醒、落盘、执行宿主、PTC 都不侵入 agent loop，
而是通过事件/服务/工具注册表接入。这一点比具体实现更值得借鉴。

mjt 当前的三个确定性缺口：

1. **工具结果超预算即丢失**：模型侧预算约 120KB，超出后中间截断，无磁盘恢复路径。
2. **会话列表全量反序列化**：`ListSessions` 对每个 `sessions/*.json` 全量 `LoadSession` + clone。
3. **模型已有能力但用户看不见**：`todo` 工具已注册但无 UI 出口；`thinking` 流在 host 边界被丢弃。

## 1. 借鉴点清单

| 机制 | harness 实现位置 | 核心设计约束 |
|---|---|---|
| 会话全文检索 | `packages/session-search/session-search`、`session-search-sqlite`；`docs/subsystems/session-search.zh.md` | 独立、可重建的索引，不绑定持久化后端；六个语义字段 `title/prompt/response/thinking/tool-call/tool-result`；查询先 NFKC + 大小写折叠；trigram 倒排 + CJK 字符对；默认 `indexThinking=true`、`indexToolResults=false`；字段权重、字节上限、scope/fields 过滤、高亮区间、流式批次与 `complete` 标记；后台分片建索引、增量同步、活跃搜索时对账；索引只在本机，删除可重建 |
| 读前写保护 | `packages/fs/fs-observation-policy`；`src/index.ts:38-118` | 事件门禁，不注册服务；按 owner 记录目标状态：未见 / 确认缺失 / 存在于某版本；`write` 对未见或缺失走 `createIfAbsent`，对已见走 `replaceIfVersion`；`edit/delete` 必须有“存在”观察并带版本；原子新鲜度检查由文件提供方执行；观察状态不持久化，恢复会话必须重新读 |
| 权限预设 | `packages/interaction/permission-presets`；`src/index.ts:57-67,156-177,201-263` | 预设把**沙箱模式**与**审批策略**两个独立 knob 捆成具名选择；有配置表、默认预设、保留名 `custom`/`auto`；`custom` 是派生当前值，不可切换；切换先写仅记日志的意图事件，再通过各 knob 自己的 setter 写入；要求底层 shell 真正施加隔离，否则加载失败 |
| 会话标题生成 | `packages/session/session-title`、`session-title-llm`、`session-title-first-prompt-llm`；`session-title/src/index.ts:446-477,845-880` | 标题是日志中的后写覆盖状态，来源区分 `fallback/provider/user`；用户改名即 pin，取消在途自动生成；确定性 fallback 先于模型生成；输入字节上限、输出 token 上限、端到端超时、取消、模型路由；辅助请求不进对话历史，也不带 agent loop 身份 |
| 重复工具调用提醒 | `packages/guard/repeat-tool-reminder`；`src/index.ts:205-244` | 纯建议，不否决、不改写调用；在 `tools/post-execute` 计数，被拒绝调用也计数；按 agent 维护“工具名 + 深度键排序后的规范 JSON 参数”连续链；阈值默认 `[3,5,8]`；`include/exclude/restartCountAfter` 控制参与链的工具；新用户消息清零；忽略嵌套/PTC 子调用；提醒通过 `additionalContexts` 追加并标注来源；只存内存 |
| 工具结果落盘 | `packages/spill/spill`、`spill-local`、`spill-policy`；`spill-policy/src/index.ts:91-156` | 文字和图片共享估算 token 预算；超预算保留首尾、插入省略标记、给出完整结果文件路径；完整文件按 session 私有目录、随机文件名、`0700` 目录与排他 `0600` 写入；保存失败或无法计量时保留原内联结果；`read` 不再落盘；清理按保留期在启动时做 |
| 执行主机 | `packages/experimental/exec-host`、`exec-host-ssh`；`docs/subsystems/exec-host.zh.md:7-35` | 注册表管理不透明 handle 与 transport；统一执行协议、auth 握手、协议 major/能力协商；每连接独立 daemon，发送过的运行不重放；运行携带目标机绝对路径的 sandbox 策略，能力不足 fail closed；SSH 严格校验主机密钥 |
| PTC 运行时 | `packages/ptc-runtime/*`、`packages/core/tool-registry-ptc` | `run_code` 独占串行；程序通过绑定调用工具，调用保留审批、guard、日志和并发规则；每个程序有工具调用额度、并行子调用上限、端到端超时、输出字节上限、V8 堆上限；`scoped-repl` 按 owner 保留顶层状态但不持久化；文件/进程由 OS 沙箱约束；失败按 `exception/timeout/abort/worker-exit/invalid-output/output-limit/protocol/sandbox-unavailable` 正交分类 |

补充两个 mjt 侧缺口（不完全是 harness 独有机制，但直接影响上述能力落地）：
**todo 状态的可视化出口** 与 **thinking 流事件透传**。

## 2. mjt 现状核实（带文件:行号证据）

### 2.1 `ListSessions` 全量反序列化

> **已修复**（见 §3.2 P0 落地说明与 `store/session_index.go`）：`ListSessions` 现在读旁路索引，不再对每个 `.json` 全量 `LoadSession`。以下为修复前证据，保留作背景。

- `internal/app/agent/core/sessions.go:209-224`：`ListSessions` 调 `store.ListSessions(st.Dir, 0)`，`limit=0` 不限制；过滤 `task-` 前缀、排序、截断都在全量返回之后。
- `internal/app/agent/adapters/store/sessions.go:287-334`：遍历 `sessions/*.json`，每个文件 `LoadSession(root, id)`（302 行），再遍历 `data.Messages` 统计 `Turns`/`Preview`（312-319 行）。无元数据旁路文件或索引。
- `internal/app/agent/adapters/store/session_cache.go:214-226` → `ensureLoadedLocked`（175-186 行）→ `readSessionFile`；`sessions.go:60-75` 用 `os.ReadFile` + `json.Unmarshal` 解析整个 JSON。
- `session_cache.go:194-212` 的 `cloneSessionData` 复制全部消息；`session_cache.go:31-38,51-73` 的缓存是全局 map，除删除墓碑外无容量淘汰，列表扫描会把所有 session 拉入内存。
- `cmd/server/handler/agent.go:13-16` 只要 50 条，底层仍先全量加载。
- 前端 `frontend/src/App.tsx:461-465` 只对已加载的 `ID/Title/Preview` 本地子串过滤；TUI `tui/model.go:124-131` 只对 `ID/DisplayTitle/Turns` 做 fuzzy 过滤。两者都不是消息正文检索。

结论：**是，全量反序列化 + 全量 clone**；`limit` 只限制最终返回，不限制 I/O。

### 2.2 `tool_dedup.go` 的 `readSeen` / loop guard 语义

- 状态**每 turn 新建**：`internal/app/agent/core/agent.go:224-228` 调 `newToolDedupState(rt.workspaceDir(), sessionID)`，turn 结束清空。
- 结构见 `tool_dedup.go:40-75`：`readSeen`、`readInFlight`、`globs`、`bashSeen`、`recent`、`hintSig/hintStreak`、classifier 熔断、`ProgressMonitor`。
- `readSeen` 键为 `规范路径|offset|limit`（`readKey`，372-385 行），只对 workspace 内路径生效（`beforeRead`，427-443 行）；只有 `err == nil && !toolResultIsError(out)` 才标记 seen（`afterRead`，445-456 行）；并发同读用 `readInFlight` 去重。
- 失效语义在 `after`（406-425 行）：`Grep` 不清缓存；`Bash` 先 `invalidate()` 再记录 `bashSeen`；其他非只读工具默认 `invalidate()`；`invalidate` 清空 `readSeen/readInFlight/globs/bashSeen`（705-712 行）。
- 命中不是“提醒后仍执行”，而是**直接不执行**：`before` 返回 hint（388-399 行），`telemetry_wire.go:141-143` 直接返回 hint；`beforeBash`（570-584 行）对完全相同命令也阻断，轮询命令给专门提示（`isPollingCommand`，586-596 行）；失败命令不记录（`afterBash`，600-611 行）。
- loop guard：`checkLoop`（123-179 行）对最近 64 个调用签名检查周期 `1..4`、连续重复默认 3 次；第一次命中只警告，第二次命中返回错误；`telemetry_wire.go:145-154` 取消当前 turn 并抛 `FatalToolError`。`recordHintCall`（198-231 行）对连续被 guard/dedup 阻断的同一调用，3 次警告、5 次停 turn。另有 LLM progress judge（`finishJudge`，660-669 行）。
- mjt 在 `internal/app/agent/core/factory.go:134-139` 明确关闭 cortex 自带 `LoopDetection`（其 Bash 前两词分桶会误杀 `cd ... && ...`）。

结论：**阻断式、turn 级、精确签名**，另有周期检测和 LLM 进展判断；与 harness 的“建议式、按 agent、阈值 3/5/8、可配置排除/重启”不同。

### 2.3 `ToolResultWriteDir` 未赋值，mjt 的截断策略

- `ToolResultWriteDir` 定义于 cortex `agent/types/agent.go:125`，默认空（230 行）；engine 在 `agent/engine/agent_execution.go:697-702` 与 `agent/engine/execution_stream.go:296-301` 读取并传给 `TruncateToolResult`。
- **mjt 侧无任何赋值**：全仓 grep 只命中 cortex 定义；`internal/app/agent/core/factory.go:99-104` 只设置 `ToolPipeline` 的 `Enabled/Authorizer/ApprovalScope/MaxConcurrent`，未设 `SpillWriter`。
- **mjt 走的是 cortex pipeline 路径**，不是 engine 直连路径：`internal/app/agent/core/runtime.go:368` 注入 `dinoCfg.ToolPipeline.Executor = rt.toolExecutor()`。因此正确接入点是 `dino.ToolPipeline.SpillWriter`。
- 截断链：
  - `session/factory/factory.go:431-450` 的 `pipelineTruncationBudget` 默认 `120_000` 字节；`session/factory/session.go:274-277` 把同一预算写到 `agentConfig.DefaultToolResultMaxLen`。
  - `agent/pipeline/truncate.go:81-125`：只有 `p.trunc.Spill != nil` 且 `len(text) > budget*8` 才尝试落盘（`const spillFactor = 8`，第 18 行）；`session/factory/factory.go:811-814` 传入 nil，所以总是走 `types.TruncateToolResult(text, budget, "", header)`。
  - `agent/types/truncate.go:160-231`：超预算做带结构化 header 的**中间截断**（保留头尾，中间 `…truncated…`），不写文件；只有 `writeDir != ""` 且超 8 倍预算才走保存路径（173-198 行）。
- 另一层**展示截断**与模型侧无关：前端 `frontend/src/components/ToolContentView.tsx:23-24,96-98` 默认前 200 行；TUI `tui/render.go:287-336` 默认 8 行、展开 120 行。
- cortex 已有现成件：`pipeline.SessionSpillWriter{Dir, SessionKey, Remote}`（`agent/pipeline/spill_session.go:16`）、`pipeline.DirSpillWriter`、`pipeline.SafeSpillSegment`、`pipeline.CleanupSessionSpill(dir, retention, now)`（同文件 75 行，**全仓无调用方**）；`session/config/config.go:142` 的 `ToolPipelineConfig.SpillWriter` 已存在并透传。

结论：模型侧单工具结果预算约 **120KB，超出后中间截断，无磁盘恢复路径**；`ToolResultWriteDir` 为空。

### 2.4 `runtime_permission.go` 的权限模型

- 四个 profile：`readonly / ask / auto / full`，见 `internal/app/agent/core/runtime_permission.go:11-18`。
- 生效优先级：**角色覆盖 > 最长 workspace 前缀覆盖 > 全局 `permission_profile`**（`EffectivePermissionProfile`，20-54 行）；`ApplyPermissionProfile` 同步到 `Toolbox.PermissionProfile`（56-62 行）；`SetPermissionProfile` 改运行时配置并立即应用（64-73 行）。
- 真正执行在 `internal/app/agent/policy/bridge.go`：
  - `commandDecision`（133-203 行）：Plan mode 先拒绝；`full` 全允许；`readonly` 只允许策略引擎判 `allow` 的命令；`ask` 强制人工确认；`auto` 或 `approval_mode=auto` 时对 `prompt` 命令调轻量 LLM 分类器，`forbidden` 仍拒绝；最后看 approval memory。
  - `authorizeWrite`（362-409 行）：`full` 允许；`readonly` 拒绝写；`auto` 对写操作分类；否则人工确认 + remember。
  - 审批模式 `manual/auto` 定义在 `internal/app/agent/policy/approval.go:21-37`；分类器在 `internal/app/agent/core/permission_classifier.go:64-117`，失败默认 fail-closed，`on_error=ask` 可回退人工；审批记忆 scope 在 `approval.go:252-319`。
- 没有 OS 级文件/进程沙箱；`readonly` 是工具/命令策略层面只读，不是文件系统隔离。

结论：**单 profile + 独立 approval_mode** 的模型，profile 混合了“能力范围”和“审批行为”，不是 harness 的“两个独立 knob + 具名预设”。

### 2.5 todo 工具在 mjt 的 tui/frontend 渲染出口

- cortex 注册 todo：`session/factory/lifecycle.go:488-503`，`sessionTools.NewTodoTool()` 是 builtin 工具之一。
- `agent/tools/builtin/task/todo.go:36-43`：`TodoTool` 只持有 `tasks map[string]*todoTask`；`Execute`（88-105 行）分派 `add/remove/update/list`；返回只有 `{task}`、`{removed}`、`{tasks,count}`（107-210 行）。**无事件类型、无 session 维度 key、无持久化**。
- mjt 前端只有参数摘要：`frontend/src/toolFormat.ts:393-399` 的 `case 'todo'` 只生成 `operation/task_id/content/...` 摘要；结果仍走通用 `ToolGroup.tsx:41-59` → `ToolContentView.tsx:191-210` 的 JSON/纯文本渲染。TUI 同样走通用工具卡 `tui/render.go:238-343`；`internal/app/agent/core/tool_summary.go:28-53` 也没有 todo 特判。
- cortex factory 构造时创建一次工具注册表（`session/factory/factory.go:696-700`），session 复用该 registry（`session/factory/session.go:606-635`）；因此同一 factory 下多个 session 会**共享 TodoTool 实例**。mjt 每个 session runtime 会 `rebuildFactory`（`internal/app/agent/core/session_runtime.go:97`），状态会随运行时重建丢失。

结论：**没有专门的 todo 渲染出口**；模型能调 `todo`，用户只能看到一段 JSON 文本；状态不持久化且跨会话可能串扰。

### 2.6 thinking 事件是否被丢弃

- cortex 会发：`session/execute.go:286-293` 把 stream 的 `reasoning` 转成 `EventTypeThinking`；类型定义在 `session/event.go:17`。
- mjt 在 `internal/app/agent/core/agent_events.go:51-59` 明确 no-op：只设置 `sawThinking`、记录 TTFT，不 emit 给 UI。
- mjt 事件 DTO 没有 thinking 类型：`internal/app/agent/core/types.go:46-57` 只列 `assistant_delta / assistant / tool_call / tool_result / notice / plan`。
- TUI 的 WS 事件 switch 在 `tui/remote.go:332-393`，无 thinking case；前端事件处理在 `frontend/src/App.tsx:280-322`，也无 thinking case。
- 历史模型 `internal/app/agent/adapters/store/types.go:24-59` 的 `Msg` 无 reasoning/thinking 字段；cortex `session/proto/mapper.go:472-486` 能映射 thinking，但落库时剥离思考分片（321-337 行）。

结论：**是，thinking 在 mjt host 边界被丢弃**；只在内部用于 TTFT 和“只有 thinking 没有正文”的错误分类。

### 2.7 其余相关现状

- 读前写保护：cortex 有全局 `fileReadHashes`（`agent/tools/builtin/fs/common.go:280-337`），`Read` 记录 hash（`read.go:102`），`Edit` 只在“之前记录过”时检查 hash（`edit.go:146`），`Write` 完全不检查（`write.go:42-86`）；hash 是进程级、带 TTL，不按 session 隔离，也不要求“必须先读”。
- 执行主机：mjt 未接入 cortex execution plane；cortex `agent/execution/tools/executor.go:12-24` 注释“未接入 in-tree agent pipeline”；mjt 审批请求设备名固定 `"local"`（`policy/bridge.go:229,250,306`）。
- PTC：mjt 工具清单见 `internal/app/agent/core/config.go:41-48`，无 `run_code`；cortex 也无 PTC 包。
- 会话标题：mjt 只有手动改名（`store/sessions.go:134-159`），空标题回退首条用户消息预览（`store/types.go:71-78`），无自动标题生成。

## 3. 逐项设计

### 3.1 工具结果落盘（P0）

**目标**：工具结果超内联预算时保留完整文件，模型看到首尾预览 + 省略字节数 + 文件路径，可用 `Read/Grep` 取回；落盘失败回退中间截断；文件私有、可清理。

**前提修正（重要）**：`agent/pipeline/truncate.go:18` 的 `spillFactor = 8`，`Spill` 只在 `len(text) > budget*8` 时被调用；而 `pipelineTruncationBudget` 传的是 120_000 字节，也就是**只有单个结果 > 960KB 才会落盘**。120KB–960KB 区间的结果依然中间截断、无恢复路径。因此“只接线 `SpillWriter`”达不到本节目标，**必须同时把触发阈值降到内联预算本身**（cortex 加法式配置，见 Phase A'）。原 Phase A 单独落地等于没做。

**状态：Phase A 已完成（2026-02 落地）**。实际实现与下列计划的差异：

- cortex `Truncation` 新增 `SpillThresholdFactor int`（0 = 旧行为 8，mjt 传 1，负数禁用落盘）；`SessionConfig.ToolPipeline.SpillThresholdFactor` 透传。
- cortex 新增 `pipeline.SecureSessionSpillWriter`（`agent/pipeline/spill_secure.go`）：目录 `0700`、文件 `0600`、`O_EXCL` 排他创建、随机文件名（不再用 callID）、拒绝符号链接的 session 目录、`Remote` 回调回退截断。`SessionSpillWriter` 保持原样兼容旧宿主。
- mjt `internal/app/agent/core/tool_spill.go`（新）：`toolResultSpillDir` / `toolResultSpillWriter` / `cleanupToolResultSpill`；`factory.go` 接线 `SpillWriter` + `SpillThresholdFactor=1` + 把 spill 目录追加进 `AllowedReadRoots`；`runtime.go` 启动时按保留期清理。
- 配置键：`tool_result_spill`（默认 true）、`tool_result_spill_dir`、`tool_result_spill_retention_days`（默认 7）。
- **只读 root 已落地**：cortex `ExternalPathApprovalTool` 现在只对读工具（`Read`/`Glob`/`Grep`）应用 `extraRoots` 免审批 + `ContextWithApprovedPrefix`；`Write`/`Edit` 即使落在 `AllowedReadRoots` 下也照常走审批（`session/factory/defined_tool.go` 的 `isReadOnlyPathTool`，测试 `TestExtraReadRootsDoNotGrantWrite`）。因此把 spill 目录（以及技能目录）加进 `AllowedReadRoots` 不再等于放开写权限。
- **Phase B 已完成（cortex v1.75.19）**：`Truncation.RetainHeadTail` 在上下文里保留首尾预览（head 60% / tail 40%，UTF-8 安全）+ 省略字节数 + 落盘路径；`SkipTools`（默认 `read`/`glob`/`grep`）永不落盘；`NoticeFormatter` 可自定义提示。mjt 侧配置键 `tool_result_spill_head_tail`（默认 true）、`tool_result_spill_skip_tools`。落盘仍走 `SecureSessionSpillWriter`（0700/0600、随机名、O_EXCL）。

**Phase A（接线 + 降阈值，合并原 A/B 的最小闭环）**

- `internal/config/config.go`：新增 `ToolResultSpill bool`、`ToolResultSpillDir`（默认 `<DataDir>/tool-results`）、`ToolResultSpillRetentionDays`。
- cortex `agent/pipeline/truncate.go`：`Truncation` 增加加法式配置 `SpillThresholdFactor int`（默认 8 保持旧行为，mjt 传 1）或等价的 `SpillAtBudget bool`；使 `len(text) > budget` 即触发落盘。**这是 Phase A 的前置条件，不是后续增强。**
- `internal/app/agent/core/factory.go:99-104`：给 `dino.ToolPipeline.SpillWriter` 赋 `pipeline.SessionSpillWriter{Dir: spillDir, SessionKey: sessionID}`，并传入上面的阈值配置。
- 同处把 `spillDir` 追加到 `dino.AllowedReadRoots`（当前只放 `skillRoots`），否则模型 `Read` 落到 data 目录会被路径审批拦截。
  - **副作用（已修复）**：`wrapWorkspacePathTools`（`session/factory/lifecycle.go:392-398`）对 `Read/Write/Edit/Glob/Grep` 统一套 `ExternalPathApprovalTool`，原先 `AllowedReadRoots` 会同时作为 approved prefix 传给内层工具的 `SafePath`，把 spill 目录放进去 = **同时放开对该目录的写权限**。已在 cortex 修复：`ExternalPathApprovalTool` 只对读工具（`Read`/`Glob`/`Grep`）应用 `extraRoots`，`Write`/`Edit` 照常审批（`isReadOnlyPathTool`）。
- `internal/app/agent/core/runtime.go`：启动时调 `pipeline.CleanupSessionSpill(spillDir, retention, time.Now())`。

**Phase B（对齐 harness 体验）**

- cortex `agent/pipeline/truncate.go`：`Truncation` 增加加法式配置（`RetainHeadTail bool`、`SkipTools []string`、`NoticeFormatter`），默认 false 保持现有“整段替换为路径”；启用时保存完整内容、保留 head/tail、中间插省略标记、末尾附 `Omitted N bytes. Full result stored at: <path>...`；跳过 `read`；保存失败回退 `TruncateToolResult`。
- cortex `agent/pipeline/spill_session.go` + 新 `secure_spill.go`：目录 `0700`、文件 `0600`、随机文件名、`O_EXCL` 排他创建、不跟随符号链接、按 session hash 分目录、保留期清理；保留 `DirSpillWriter` 兼容旧宿主。
- cortex `agent/pipeline/types.go`：只加字段/可选接口，不改 `SpillWriter` 签名。

**兼容性**：Phase A 需要 cortex 一个加法式阈值字段（默认值保持旧行为）；Phase B 全为加法字段，默认关闭。

**分层**：mjt config（L2）+ core（L4）；cortex pipeline 内部。不涉及 adapters 向上引用。

**工作量与风险**：Phase A 1-1.5 天（含 cortex 阈值字段 + 测试）；Phase B 2-3 天。风险：磁盘增长/敏感内容落盘（`0700/0600` + 保留期 + 不索引 spill 文件）、模型能否读 spill 路径（`AllowedReadRoots`，见上副作用）、远程会话路径不可达（`SessionSpillWriter.Remote` 回调返回错误并回退截断）。

### 3.2 会话全文检索 + 元数据索引（P0/P1）

**目标**：不改变现有 JSON session 格式，提供跨会话/单会话正文检索、字段过滤、高亮摘要、增量索引、可重建索引；顺带解决 `ListSessions` 全量反序列化。

**改哪里**

- 新增 `internal/appdto/session_search.go`：查询、字段枚举、命中、摘要、高亮区间 DTO。
- 新增 `internal/app/agent/adapters/store/search_index.go`（索引打开/迁移/重建/关闭）、`search_writer.go`（会话→文档/倒排）、`search_query.go`（候选、校验、排序、摘要）、`search_fold.go`（NFKC + 大小写折叠、trigram/CJK 字符对）。
- 修改 `internal/app/agent/adapters/store/session_cache.go`：`cachedSaveSession`、`cachedSaveSessionTitle`、`cachedTouchSession`、`evictSessionCache`、`DeleteSession` 标记索引 dirty；`ListSessions` 优先读索引中的 session 元数据表，缺失回退全量读取并补建。
- 修改 `internal/app/agent/adapters/store/sessions.go`：新增 `SearchSessions`；复用 `sessionPreview`/`inputEnvelopeText`/`splitSkillPrompt` 的规范化逻辑索引 `prompt` 字段。
- 修改 `internal/app/agent/core/sessions.go`、`internal/app/agent/agent.go`：暴露 `SearchSessions`，保持 `ListSessions` 签名。
- 修改 `cmd/server/handler/agent.go`、`cmd/server/router/router.go`：`GET /api/sessions` 支持 `q/fields/limit`，或新增 `GET /api/sessions/search`；注意与 `/:id` 路由的静态段顺序。
- 修改 `frontend/src/api.ts`、`frontend/src/App.tsx`、`frontend/src/types.ts`：搜索框非空时调服务端检索，展示 snippet/highlight；空查询保持本地元数据过滤。
- TUI：`tui/commands.go` 加 `/search <query>`，`tui/remote.go` 调 HTTP 搜索，`tui/render.go` 展示结果；`/resume` 的 fuzzy 过滤保留为元数据快速过滤（TUI 全文检索可放 P2）。

**索引与查询设计**

**P0 元数据索引不引 SQLite**：`ListSessions` 只需要 `id/title/updated/turns/preview` 五个字段。用纯 Go 旁路元数据（`<DataDir>/cache/sessions-index.json`，原子写 + 版本号）即可解决 2.1 的全量反序列化，无需新增依赖。**SQLite 决策推迟到 P1 全文检索单独评估**——当前 `modernc.org/sqlite v1.23.1` 与 `glebarez/sqlite` 都是 `go.mod` 的 **indirect** 依赖，mjt 代码零 import；一旦直接 import 会变 direct 并触发 `go mod tidy` 重排，且 1.23.1 是 2023 年版本，CJK/trigram 与 `LIKE` 行为需实测。

**P0 已落地（`internal/app/agent/adapters/store/session_index.go`）**：旁路索引按 `size + mtime` 判定会话文件是否变更，只对变更的文件重读并刷新条目；索引缺失/损坏/版本不匹配时从 session 文件重建。写路径（`SaveSession`/`TouchSession`/`RenameSession`/`NewSessionFile`/`DeleteSession`）同步更新索引，因此未 flush 的 turn 也能立即出现在列表里。`ListSessions` 现在只做 `ReadDir` + `stat`，不再反序列化历史；`BenchmarkListSessions` 覆盖该路径。

**P1 已落地（`internal/app/agent/adapters/store/search_index.go`）**：纯 Go 倒排索引（未引入 SQLite，避免 CGO），落在 `<DataDir>/cache/session-search/session-search.json`（目录 `0700`、文件 `0600`，原子写）。文档按会话聚合，字段为 `title` / `prompt`（解包 `Input: {}` 与 skill prompt）/ `response` / `tool-call`（名称 + 参数）/ `tool-result`；`thinking` 未持久化故留空。折叠用 `golang.org/x/text/unicode/norm` 的 NFKC + 小写。倒排表是 trigram（≥3 码位）与 CJK 字符对（1-2 码位 CJK 词）；其余短词退化为线性扫描。查询按空白分词、词间 AND，候选在折叠文本上 `strings.Contains` 校验，按字段权重（title 4 / prompt 3 / response 2 / tool-call 1.5 / thinking 1 / tool-result 0.5）× 词频 + 字段长度归一化打分，再按分数、时间、ID 排序。命中返回围绕最佳匹配的片段与 **UTF-16** 高亮区间（与 React `slice` 一致，TUI 需先转 rune）。

增量：`SaveSession` / `TouchSession` / `RenameSession` / `SaveGeneratedSessionTitle` 在**释放会话缓存锁之后**调用 `searchIndexMarkDirty`（用内存数据直接重建该会话文档，避免缓存锁与索引锁互等）；`DeleteSession` 调 `searchIndexForget`。查询时 `searchIndexSync` 按 `size + mtime` 对账磁盘文件：变更的重读、消失的丢弃、`size == -1`（内存写入尚未落盘）的保留并记下当前 stat。索引缺失/损坏/版本不匹配时从 session 文件重建（`TestSearchSessionsRebuildsCorruptIndex`）。**P2 已落地**：`thinking` 字段索引（`store.Msg.Thinking` 落盘，`core` 在每轮结束时调 `store.AttachSessionThinking` 把该轮 reasoning 盖到最后一条 assistant 消息上，`searchDocFromSession` 索引它；默认字段集仍不含 thinking，需显式 `fields=thinking`）；workspace scope（`searchDoc.Workspace` 取自 `SessionData.Workspace`，查询侧 `SearchOptions.Workspace` 按路径比较，`/cd` 改目录时 `cachedSaveSessionWorkspace` 会 `searchIndexMarkDirty` 让 scope 立即生效）；250ms 查询超时（`core.searchQueryTimeout`，`searchIndexSync` 按 deadline 提前返回并置 `complete=false`，已索引部分照常返回）；TUI `/search`（`tui/search_panel.go` 面板 + `tui/search_resume.go` 恢复命中会话，本地走 `agent.SearchSessions`、远端走 `GET /api/sessions/search`，`tui/remote_search.go`）；Web 侧边栏在查询非空时多一个「仅当前工作目录」开关，勾上就带 `workspace=current`（服务端解析成 runtime 当前 working directory）；**后台防抖 worker**（`store/search_worker.go`：每个 data dir 一个 goroutine，写入/删除通知 200ms 防抖后跑一次 `searchIndexSync`，两次对账间隔 ≥1s；查询侧 `SearchOptions.Sync=false` 时不再同步对账，索引有 pending 就返回已索引部分 + `complete=false` 并唤醒 worker，`hasPendingLocked` 按 `size + mtime` 判断 pending；`SearchSessions` 保持 `Sync=true` 以兼容“调用方要完整结果”的场景）。

- 索引位置：`<DataDir>/cache/session-search/`，目录 `0700`、文件 `0600`；schema 版本与折叠版本写入元数据，不匹配时删除重建。
- 表：`sessions(session_id, title, updated, workspace, revision, ...)`、`docs(session_id, seq, field, text, folded, time)`、`doc_trigrams(trigram, doc_id)`、`doc_cjk(pair, doc_id)`。纯 Go 实现（P1 全文检索阶段再决定是否引入 SQLite，避免 CGO）。
- 字段：`title`、`prompt`（`Role=="user"`，先解包 `Input: {...}` 与 skill prompt）、`response`（`Role=="assistant"`）、`tool-call`（`Msg.ToolCalls` 名称+参数）、`tool-result`（默认关闭）、`thinking`（`Msg.Thinking`，每轮结束时由 `store.AttachSessionThinking` 落盘）。
- 查询：空白分词；≥3 码位用 trigram 交集选候选；1-2 个 CJK 字符用 CJK 字符对表；其他短词按时间倒序窗口扫描；候选在折叠文本上 `strings.Contains` 校验；按字段权重（title 4 / prompt 3 / response 2 / tool-call 1.5 / thinking 1 / tool-result 0.5）、词频、文本长度、时间排序；摘要围绕最佳匹配返回 UTF-16 区间（与 React 切片一致）。**实现成本提醒**：Go 侧算 UTF-16 偏移需 `utf16.Encode` 转换，TUI 用 rune 切片，两套偏移要分开返回或明确只服务 Web。
- 增量：保存/删除 session 时 `MarkDirty(id)` 并唤醒 worker；查询最多等 250ms（`SearchOptions.Timeout`，仅 `Sync=true` 时生效），超时返回已索引部分并带 `complete=false`。后台 worker（`store/search_worker.go`）在 200ms 防抖后对账磁盘文件，覆盖跨进程写入与磁盘删除；查询侧 `Sync=false`（`core.SearchSessionsScoped` 走这条）不等对账，pending 时直接返回部分结果并唤醒 worker。索引是派生物，损坏可直接删除重建。
- 元数据索引：`ListSessions` 先查 `sessions` 表按 `updated` 排序取 `limit`；只有索引缺失/版本不匹配才全量读 JSON 补建。**即使不做全文检索，也先解决 2.1 的性能问题。**

**cortex API**：无改动。

**分层**：`internal/appdto`（L2）放 DTO；`adapters/store`（L3）放索引；`core`（L4）薄封装；`cmd/server`、`tui`、`frontend`（L6）调用 L4。符合 `scripts/check-layers.sh`。

**工作量与风险**：P0 元数据（旁路 JSON）1-2 天；P1 全文检索 3-5 天（含 SQLite 选型评估）。风险中等（CJK/折叠正确性、索引新鲜度、SQLite 文件锁、隐私）。缓解：索引可重建、版本化 schema、异步 worker、查询超时返回部分结果、默认不索引工具结果和 thinking。

### 3.3 读前写保护（P1）

**目标**：对已存在文件的 `Write/Edit` 要求本会话先 `Read`；读后文件被外部修改则拒绝并提示重读；读缺失路径后允许“创建但不覆盖并发创建者”；观察状态不持久化。

**改哪里（cortex）**

- 新增 `agent/tools/builtin/fs/observation.go`：`ObservationStore`，按 `sessionID -> targetKey -> {present|absent, hash, mtime, size}` 存储；`sessionID` 从 `types.SessionIDFromContext(ctx)` 取（pipeline 在 `agent/pipeline/pipeline.go:126-127` 注入，engine 在 `agent/engine/agent_tools.go:63-64` 注入）。
  - **实现约束**：`NewReadTool/NewWriteTool/NewEditTool` 在 `session/factory/lifecycle.go:488-503` 无 session 创建，store 必须是**进程级单例 + 每次调用从 ctx 取 sessionID 分桶**，不能在构造时绑定 session；`ExternalPathApprovalTool.Execute` 会原样透传 ctx（`ctx2 := ctx`），sessionID 能到达内层工具。
- 修改 `agent/tools/builtin/fs/common.go`：保留 `fileReadHashes` 作为 legacy 路径，新增 observation store 的读取/写入/校验。
- 修改 `read.go`：成功读取记录 present + hash/mtime/size；`os.IsNotExist` 记录 absent 后再返回原错误。
- 修改 `write.go`：未见/absent 走 `createIfAbsent`（已存在则返回 `FS_NOT_OBSERVED`）；present 走 `replaceIfVersion`（不匹配返回 `FS_STALE_VERSION`）；成功后更新观察。
- 修改 `edit.go`：必须有 present 观察（absent → `FS_NOT_FOUND`，未见 → `FS_NOT_OBSERVED`）；在现有 `lockPathMutation` 锁内做版本校验后原子写。
- `session/config/config.go` 的 `ToolConfig` 增加 `FsObservationPolicy bool`（默认 false，保持所有 cortex 宿主兼容）；`session/factory/lifecycle.go:488-503` 创建 fs 工具时传入 observation store；新增加法式构造函数，原 `NewReadTool/NewWriteTool/NewEditTool` 行为不变。

**改哪里（mjt）**

- `internal/config/config.go` 增加 `fs_observation_policy`（mjt 默认 true，可关）；`internal/app/agent/core/factory.go` 映射到 `dino.Tools.FsObservationPolicy`。
- `internal/app/agent/prompt` 加简短指引：编辑/覆盖已有文件前先读。
- `tool_dedup.go` 的 `readSeen` 继续只做去重提示，不承担写保护（把“turn 级去重”和“session 级观察”拆开）。

**兼容性**：全部加法；默认关闭，旧宿主行为不变。

**分层**：cortex 内部；mjt 只动 L2 config 与 L4 core/factory。

**工作量与风险**：2-3 天；风险中等（校验后 rename 前的并发修改窗口、符号链接/硬链接真实路径、Windows 文件锁、模型多一次读的体验）。测试覆盖：未读编辑、未读覆盖、读后外部修改、缺失文件读后创建、并发创建、子代理 session 隔离、legacy 关闭行为。

### 3.4 权限预设（P1/P2）

**已落地**：
- `internal/config/permission_presets.go`（从 `config.go` 拆出以守住 800 行上限）：`PermissionPreset` 结构、`BuiltinPermissionPresets()`（readonly/ask/auto/full，`full` 带 `requires_confirmation`）、`Config.EffectivePermissionPresets()`（同名覆盖内置、自定义追加）、`normalizePermissionPresets`；`Config` 新增 `PermissionPresets` / `DefaultPermissionPreset` / `PermissionSkipConfirmations`。
- `internal/appdto/permission.go`：`PresetOption`、`PermissionCatalog`（含 `default_preset`、`current`、`skip_confirmations`、`custom_profile`、`custom_approval_mode`）、`PermissionPresetCustom`。
- `core/permission_presets.go`：`PermissionCatalog`、`CurrentPermissionPreset`（存盘预设仍匹配则用它，否则按当前 profile+approval 匹配，都不匹配返回 `custom`）、`SetPermissionPreset`（写 profile + 会话级 approval mode，`full` 无确认返回 `ErrPresetNeedsConfirm`，`custom` 不可选）、`SaveSessionPermissionPreset`（无 live runtime 时只写盘）、`applySessionPermissionPreset`。
- **共享 `ApprovalPolicy` 修复**：`Runtime` 新增 `ApprovalMode()` / `SetApprovalMode()`（会话 runtime 只改自己的 `Config.ApprovalMode`，不改共享 `Policy`），`BridgeHost` 新增 `ApprovalMode func() string`，`policy/bridge.go` 的 `commandDecision` 与 `authorizeWrite` 均改用 `b.approvalMode()`；`readyMsg`、`/mode`、`/config`、`settings`、后台任务 profile 派生都改读 `rt.ApprovalMode()`。`TestSessionApprovalModeIsolation` 守住跨会话不串扰。
- **每会话持久化**：`store.SessionData.PermissionPreset` + `store.SaveSessionPermissionPreset`；`NewSessionRuntime` 在 `ApplyPermissionProfile` 后应用会话预设。
- **HTTP**：`GET /api/permission-presets`、`GET /api/sessions/:id/permission`、`PUT /api/sessions/:id/permission`（`full` 无 `confirm` 返回 409；未知预设 400；未知会话 404）。
- **WS**：`set_permission_preset`（`{preset, confirm}`）切预设并回 `ready`；`ready` 增加 `permission_preset` / `permission_presets` / `permission_skip_confirmations`。
- **TUI/CLI**：`/permission` 无参输出预设表与当前预设，`/permission <preset>` 切预设，未知名字报错；`/mode` 与 shift+tab 走会话级 `SetApprovalMode`。
- **前端**：`Composer` 新增 `PermissionPresetSwitch` chip（列预设、显示 `profile · approval_mode`、`full` 带「需确认」），`App.tsx` 发 `set_permission_preset`；`frontend/dist` 已重建。
- **预设编辑 UI + full 二次确认（P2 已落地）**：`appdto.SettingsPayload` 增加 `permission_presets`（生效预设表：内置 + 配置覆盖）/ `default_permission_preset` / `permission_skip_confirmations`，`SettingsUpdate` 增加同名可写字段；`core/settings_update.go` 新增 `normalizePresetRows`（空行丢弃、缺 name / 无效 profile / 无效 approval_mode / 重名报错）与 `knownPresetName`（默认预设必须存在），改动记入 `Applied`。前端 `controls.tsx` 新增 `PermissionPresetsTable`（名称 / 权限画像 / approval_mode / 显示名 / 说明 / 需确认 / 删除 + 添加预设），接在设置面板「权限与审批」分区，并带默认预设下拉与「跳过预设确认」开关；`tomlPreview` 输出 `[[permission_presets]]` 块。`Composer` 的 `PermissionPresetSwitch` 选中 `requires_confirmation` 的预设时先在 chip 内弹一层确认（`role="alertdialog"`），确认才带 `confirm:true` 下发，不再依赖服务端 409 报错。
- **未做**：无（预设编辑与 `full` 确认均已落地）。

**目标**：保留现有 `readonly/ask/auto/full` 语义，提供具名预设（把 `permission_profile` 与 `approval_mode` 捆绑）、默认预设、`custom` 派生、每会话持久选择和 UI catalog；不引入 OS 沙箱。

**改哪里（mjt）**

- `internal/config/config.go`：新增 `PermissionPreset` 结构（`profile`、`approval_mode`、`label`、`description`、`requires_confirmation`）、`PermissionPresets` 表、`DefaultPermissionPreset`、`PermissionSkipConfirmations`。默认表提供 `readonly/ask/auto/full`。
- `internal/appdto/permission.go`：`PresetOption`、`PermissionCatalog`、`PermissionSelection`。
- `internal/app/agent/core/runtime_permission.go`：新增 `CurrentPermissionPreset`、`SetPermissionPreset`、`PermissionCatalog`；`custom` 为派生值（当前 profile+approval 不匹配任何预设时返回，不可切换）；未知预设报错。
- 每会话持久化：`store/types.go` 的 `SessionData` 增加 `PermissionPreset`（旧 JSON 为空，兼容）；`sessions.go` 保存/读取；`session_runtime.go` 在 `bindSession` 后应用会话预设。
- 解决共享 `ApprovalPolicy`：`NewSessionRuntime` 把 `Policy: parent.Policy` 共享（`session_runtime.go:72-81`），`SetMode` 会影响所有会话。设计上给 `Runtime` 增加会话级 approval mode override，`buildBridge` 的 `BridgeHost` 增加 `ApprovalMode func() string`。
- `policy/bridge.go`：**三处**都要改用会话级 approval mode，不能只改 `commandDecision`：① `commandDecision`（133-203 行）里的 `b.Policy.Mode()` 判断（含 157 行 `ApprovalAuto` 分支）；② `authorizeWrite`（362-409 行）；③ 审批记忆写入路径。否则 `auto` profile + 会话级 `manual` 的组合会算错。预设切换仍通过 profile + mode 两个真实 knob 写入。
- `cmd/server/handler/agent.go`、`router/router.go`：新增 `GET /api/permissions/presets`、`PUT /api/sessions/:id/permission`；`readyMsg` 带 `permission_preset` 和 catalog。
- `frontend/src/types.ts`、`App.tsx`、会话头部：显示当前预设与下拉切换，`full` 弹确认；`tui/commands.go`、`tui/render.go`、`tui/remote.go` 支持 `/permission`。

**cortex**：不需要改公开 API（只用现有 `permission_profile` 与 `approval_mode`）。

**兼容性**：现有 `/permission readonly|ask|auto|full` 继续有效；默认预设从当前配置派生；`custom` 保留为派生值；新增字段对旧 session JSON 透明。

**分层**：config/appdto（L2）；core/policy（L4）；handler/tui/frontend（L6）。

**工作量与风险**：配置级 1-2 天；加持久化、共享 policy 修复和 UI 约 3-4 天。风险中等（预设名与 profile 名混淆、共享 policy 跨会话串扰、`full` 确认被绕过、旧 `/permission` 回归）。

### 3.5 会话标题生成（P1）

**已落地**：`store/types.go` 增加 `TitleSource`/`TitleUpdatedAt`，`store/sessions.go` 增加 `SaveGeneratedSessionTitle`（缓存锁内拒绝覆盖 `user` pin，`RenameSession` 清空标题即取消 pin）；`core/title.go` 实现 `fallbackSessionTitle`（复用导出的 `store.SessionPreview`）、`sanitizeGeneratedTitle`（首行、去 Markdown/引号、80 rune 截断）、`generateTitle`（`lightweightLLMConfig` + 超时，辅助请求不进历史）、`maybeGenerateSessionTitle`（`finishTurn` 后异步触发，先写 fallback 再升级 provider 标题，失败重试一次后静默保留 fallback）、`RefreshSessionTitle`；`config.go` 新增 `TitleGeneration`（默认 true）/`TitleModel`/`TitleMaxInputBytes`/`TitleMaxOutputTokens`/`TitleTimeoutSeconds`；`Event.SessionID` + `session_title` 事件经 WS 下发，前端只更新对应会话名；`POST /api/sessions/:id/title/refresh`（`?force=1` 可覆盖用户 pin）；TUI 不处理该事件（不展示标题）。**Web 会话列表的「刷新标题」按钮已落地**：`api.ts` 新增 `refreshSessionTitle(id, force?)`，`SessionItem` 菜单新增「刷新标题」（仅在传入 `onRefreshTitle` 时渲染），`App.tsx` 的 `refreshTitleById` 调路由并就地更新列表标题，用户 pin 的标题不被覆盖时提示「标题未变」。

**目标**：首条用户消息后异步生成标题；模型不可用/失败时立即有确定性 fallback；用户手动改名后 pin；输入/输出/超时有界；不阻塞 turn。

**改哪里（mjt）**

- `internal/config/config.go`：`TitleGeneration bool`（交互会话默认 true，`rt.Automated()` 关闭）、`TitleModel string`、`TitleMaxInputBytes`、`TitleMaxOutputTokens`、`TitleTimeoutSeconds`。
- `store/types.go`：`SessionData` 增加 `TitleSource string`（`fallback/provider/user`）与可选 `TitleUpdatedAt`。
- `store/sessions.go`：`RenameSession` 设 `TitleSource=user`；新增 `SaveGeneratedSessionTitle(root, id, title, source, expectedSource)`，缓存锁内检查当前不是 `user` 才写；`cachedSaveSessionTitle` 不修改 `Updated` 排序。
- 新增 `internal/app/agent/core/title.go`：`fallbackSessionTitle`（复用 `sessionPreview` 的输入解包与 skill prompt 折叠）、`GenerateSessionTitle`（用 `lightweightLLMConfig` 创建 provider，`ThinkingLevel=off`，`MaxTokens` 小上限，超时 context；只发首条或前几条用户消息的 JSON 数组，禁工具调用；取首行、去 Markdown 强调、按 `maxSessionTitleRunes=80` 截断）。
- `agent.go` 的 `finishTurn` 或首条用户消息后触发异步生成；`rt.Automated()`/子代理/已有 `user` 标题跳过；生成前再查 `TitleSource`。
- `agent_events.go` emit `session_title` 事件；`handler/agent.go`/`router.go` 加 `POST /api/sessions/:id/title/refresh`；`frontend/src/api.ts`/`App.tsx` 与 TUI 刷新标题。

**cortex**：不需要改公开 API；复用现有 `session/config.CreateLLMProvider` 与 `lightweightLLMConfig`。

**兼容性**：新增字段对旧 JSON 透明；手动改名行为不变；自动标题只写 `Title`，空标题仍回退 `Preview`。

**分层**：store（L3）持久化；core（L4）生成；handler/tui/frontend（L6）展示。

**工作量与风险**：1-2 天；风险低到中等（额外 LLM 成本/延迟、提示注入、与手动改名竞态、标题语言/长度不稳定）。缓解：仅交互会话、超时短、无工具、失败保留 fallback、手动改名优先。

### 3.6 重复工具调用提醒（P1）

**状态：已完成**。落地实现与下列计划的差异：

- 新增 `internal/app/agent/core/tool_repeat_reminder.go`：`repeatChain`（规范化 JSON 参数键、阈值 `[3,5,8]`、`include/exclude/restart_after`）；`exclude` 工具透明、`restart_after` 成功调用清链且自身不计数；被 hint 阻断的调用同样计数（`observeRepeat(..., false)`）。
- `telemetry_wire.go` 三处调用点（hint 分支、无 turn 分支、正常执行分支）在 `dedup.after` 之后调 `rt.remindRepeat`，命中时 `emitNotice` + `steerActiveTurn("[repeat-reminder] ...")`，不阻断调用、不改写结果。
- `checkLoop` 的 period-1 分支默认关闭（交给提醒链），只保留 period 2-4 的 A-B-A-B 检测；`loop_guard_hard_stop = true` 可恢复旧行为。`invalidate()` 不清 `repeatChain`（chain 是独立结构，不受文件缓存失效影响）。
- 配置键：`repeat_reminder_thresholds` / `_include` / `_exclude` / `_restart_after` / `loop_guard_hard_stop`。

**目标**：引入 harness 式“建议而非阻断”的精确重复提醒；保留现有周期检测与 progress judge 作兜底；降低 `checkLoop` 在 3-4 次重复就停 turn 的误杀。

**改哪里（mjt）**

- `internal/config/config.go`：`RepeatReminderThresholds`（默认 `[3,5,8]`）、`RepeatReminderInclude`、`RepeatReminderExclude`（默认 `todo`、`update_plan`）、`RepeatReminderRestartAfter`（默认 `job_output`、`background_task`、`question`）、`LoopGuardHardStop`（默认 false）。
- `internal/app/agent/core/tool_dedup.go`：
  - 增加 per-session/per-turn 的 `repeatChain`：key 为 `toolName + canonical(args)`；canonical 对 map 递归键排序后 JSON 序列化。
  - 达阈值返回提醒文本（首个阈值简短提醒，后续带工具名、连续次数、参数预览截断到 500 字符）。
  - `restartCountAfter` 的成功调用清空链且自身不计数；`exclude` 工具透明；`include` 非空时只跟踪匹配工具。
  - 只在直接模型调用上计数；子代理 session 通过 `matchesSession` 排除。
- `telemetry_wire.go`：在 `handleHintCall` 与正常执行路径的 `dedup.after` 之后调 `observeRepeat`；命中时通过 `rt.steerActiveTurn("[repeat-reminder] ...")` 或 `emitNotice` 追加提醒，不阻止调用、不改写结果。
- 调整 `checkLoop`：周期 1 的精确重复交给 `repeatChain` 的 3/5/8 提醒；`checkLoop` 只负责周期 2-4 的 A-B-A-B 等循环，首次警告、再次按 `LoopGuardHardStop` 决定是否停 turn。`recordHintCall` 保留为“被 guard 阻断调用”的安全阀。
  - **与现有 `checkLoop` 的重叠必须写清**：`checkLoop` 的 period=1 分支（`tool_dedup.go:154-179`）就是“精确重复 3 次”检测，与新 `repeatChain` 阈值 `[3,5,8]` **完全重叠**；`d.recent` 是环形缓冲、`repeatChain` 是独立结构。两者在同一处（`telemetry_wire.go`）调用，**调用顺序与状态清理必须明确**：`invalidate()`（705-712 行）是否清 `repeatChain` 要定义，否则会出现“提醒 3 次又被 checkLoop 停 turn”。

**cortex**：不需要改公开 API。

**兼容性**：默认行为从“第 4 次精确重复就停 turn”变为“3/5/8 次提醒，周期 2-4 仍可停”，是有意的行为变化；通过配置可恢复更严格策略。现有 `LoopGuardRepeats/LoopGuardPeriod` 继续控制周期检测。

**分层**：config（L2）+ core（L4）。

**工作量与风险**：1-2 天；风险中等（与现有 `checkLoop`/progress judge 重复提醒、轮询类命令误报、子代理/自动化会话计数污染）。缓解：默认排除/重启列表、自动化会话关闭、单测覆盖 `restartCountAfter` 与周期检测边界。

### 3.7 执行主机 / SSH（**不做**）

**决定**：不做。mjt 是 local-first 单二进制，cortex 的 execution plane 尚未接入 in-tree pipeline；完整 SSH backend 需要主机密钥/认证、路径越界、SFTP 依赖、审批与远端语义、取消/超时、无 OS 沙箱等，安全面大、平台差异多，超出当前定位。

**若未来要做**：复用 cortex `agent/execution` 的 `Backend`/`Router`/`EdgeBackend` 与 `execution/tools.NewExecutor`/`SessionToolSchema`，新增 `KindSSH` + SSH backend（`golang.org/x/crypto/ssh` + SFTP），mjt 侧新增 `[[exec_hosts]]` 配置与 `adapters/exechost`（L3），审批请求 `Device` 从固定 `"local"` 改为目标 handle。工作量 5-10 天，风险高。

### 3.8 PTC 运行时（**不做**）

**决定**：不做。mjt 是 Go 单二进制、本地优先，无 Node 运行时；cortex 无 PTC 包；Go 可选 JS 引擎不支持完整 TypeScript/async/Promise 语义。PTC 的收益（减少 round-trip/token）不足以抵消运行时、沙箱、审批透传、输出截断、持久状态与 UI 的复杂度。引入外部 Node 进程会破坏“单二进制/本地优先”的部署假设。

**若未来要做**：cortex 新增 `agent/ptc` 运行时接口与 `agent/toolregistry/ptc`；mjt 在 `config.go`/`factory.go`/`tools.go`/`policy/bridge.go`/`agent_events.go` 与 `tui`/`frontend` 接入。工作量 4-8 周以上，风险很高。

### 3.9 todo 渲染出口（P1，**已完成**）

**目标**：模型调用 `todo` 后，TUI 和 Web 显示当前会话的待办清单（pending/in_progress/completed/cancelled），状态按会话隔离。

**改哪里**

- cortex `agent/tools/builtin/task/todo.go`：`tasks` 从单实例 map 改为按 `types.SessionIDFromContext(ctx)` 分桶（或每会话创建实例）；`opAdd/opRemove/opUpdate/opList` 返回增加完整 `tasks` 快照（加法字段，保留原 `task`/`removed`）；导出 `TodoTask`/`TodoState` 类型。
  - **现状风险描述修正**：mjt 每个 session runtime 都 `rebuildFactory`（`session_runtime.go:97`），每个 session 建自己的 factory，所以实际串扰窗口比“跨会话串扰”小：**主要是同一 session 多次 rebuild 之间状态丢失**（用户看到 todo 突然清空），跨会话串扰只发生在共享同一 factory 的多个 session。修法不变（按 ctx sessionID 分桶），但主驱动力是“状态不丢失”。
- mjt `internal/appdto/todo.go`：todo 状态 DTO。
- mjt `internal/app/agent/core/telemetry_wire.go`：工具执行后若 `name == "todo"`，解析结果中的 `tasks` 并 `emit(Event{Type:"todo", ...})`；`core/types.go` 增加事件类型。
- `tui/remote.go` 处理 `kind=="todo"`；`tui/model.go` 保存当前 todo；`tui/render.go` 增加清单面板。
- `frontend/src/App.tsx` 处理 `kind=="todo"`；新增 `frontend/src/components/TodoPanel.tsx`；`frontend/src/types.ts` 增加 Item 类型；`toolFormat.ts:393-399` 摘要保留。
- 可选持久化：`SessionData` 增加 `Todos`，第一阶段可只做会话内内存。

**兼容性**：cortex 返回多一个 `tasks` 字段，旧客户端忽略；按 session 分桶修正共享 registry 下的状态串扰；mjt 新增事件类型，旧前端忽略未知 kind。

**分层**：cortex tool；mjt appdto（L2）、core（L4）、tui/frontend（L6）。

**工作量与风险**：1-2 天；风险低到中等（每次返回完整列表略增 token、跨 session 隔离、UI 状态同步）。

**已落地**（cortex v1.75.18 + mjt `bea7588`）：cortex todo 按 ctx sessionID 分桶，add/remove/update 均返回完整 `tasks` 快照；mjt 新增 `appdto.TodoState`、`core/todo_events.go`（在 `telemetry_wire.go` 工具执行后 emit `todo` 事件）、TUI 清单面板（`tui/todo_panel.go`，含远端 TUI）与 Web 待办卡（`frontend/src/App.tsx` + `styles.css`），纯文本输出打印清单。**持久化也已落地**：`store.SessionData.Todos` + `store.SaveSessionTodos`，`core/todo_events.go` 的 `emitTodoEvent` 每次写盘，`ready` 快照带 `todo` 字段供重连恢复（TUI `tui/remote.go`、Web `App.tsx` 各自回填），空清单会清掉旧列表。

### 3.10 thinking 事件透传（P1）

**目标**：把 cortex 已产生的 `EventTypeThinking` 实时展示给 TUI/Web，默认折叠、不持久化、不影响主回答文本；保留现有 TTFT 与“只有 thinking”错误分类。

**改哪里（mjt）**

- `internal/app/agent/core/agent_events.go:51-59`：在原有 `sawThinking`/TTFT 逻辑基础上，`if ev.Content != ""` 时 `emit(Event{Type:"thinking_delta", Content: ev.Content})`；必要时先 `flushAssistantSegment` 保证顺序。
- **事件通道容量（前置条件，否则会丢事件）**：cortex `session.DefaultConfig()` 的 `OutputBufferSize` 是 **10**（`session/session.go:56`），mjt 的 `CreateSession` 未传 `WithOutputBufferSize`；`emit` 在 output 满时阻塞最多 5 秒后**丢事件**（`session/emit.go:98-116`）。现在 thinking 被 host 吞掉所以没暴露；透传后 reasoning delta 频率远高于正文 chunk，10 格缓冲会被打满 → 丢事件（包含正文 chunk）。**必须同时调大**（mjt 侧一行 `cortexsession.WithOutputBufferSize(...)`，建议 ≥256）。这是本节最容易翻车的一项。
- `internal/app/agent/core/types.go:46-57`：注释补充 `thinking_delta` 事件类型（字段复用 `Content`）。
- `tui/remote.go:332-393`：增加 `case "thinking_delta"`，累积到单独的 thinking 状态；`tui/model.go` 加字段；`tui/render.go` 增加折叠的“思考中/思考”块。
- `frontend/src/App.tsx:280-322`：事件 switch 增加 `thinking_delta`，追加到 `kind:'thinking'` 的临时 timeline item；`frontend/src/types.ts` 增加 Item 类型；新增 `frontend/src/components/ThinkingBlock.tsx`（默认折叠可展开）；`groupTimeline` 不把 thinking 合并进 assistant。
- `cmd/server/handler/agent_ws.go:525-527` 已按 `ev.Type/ev.Content` 透传，无需改动。
- 配置：`show_thinking`（默认 true；自动化/后台会话可关闭）；不写入 `SessionData`，不进入搜索索引。
  - **订正**：`show_thinking` 已落地为**展示开关**（`config.ShowThinking`，`core/agent_events.go` 的 `showThinking()` 在 `Automated()` 时恒为关）；
    请求侧「模型是否产生 thinking」由 `reasoning_effort` 决定，两者不要混用。
  - **订正**：`SessionData` 持久化与搜索索引这两句已被 P2「全文检索增强」推翻 —— `st.thinking` 现在会写入
    `SessionData.Thinking` 并进入搜索索引，`show_thinking=false` 只掐事件转发，不影响落盘与索引。

**cortex**：不需要改公开 API；`session/execute.go:286-293` 已发 `EventTypeThinking`，`session/event.go:17` 已有类型。注意 `Event` 同时有 `Content`/`Thinking` 字段，mjt 读 `Content`，可兼容 `Thinking` 兜底。

**兼容性**：新增事件类型，旧客户端忽略；不改变持久化格式；不改变模型请求。

**分层**：appdto（L2）放 DTO；core（L4）发事件；tui/frontend（L6）渲染。

**工作量与风险**：1 天（含 OutputBufferSize 调整）；风险低到中（UI 噪音/隐私 + 事件丢包，已由前置条件覆盖）。必须默认折叠、可按会话关闭、不混入 assistant 正文、不持久化。

## 4. 优先级表

排序原则：**先做卡在 coding 循环上的项（工具结果丢失、破坏性写入、推理不可见），再做增强项；远程执行和 PTC 成本高、安全面大，后置或不做。**

> **为什么 harness 对齐是必需品而非锦上添花**：mjt 是 coding agent，核心循环是「读代码 → 改代码 → 跑测试 → 看结果」。`go test`、`grep -r`、`git diff`、构建日志的输出经常超 120KB，被截断后模型只能猜——这是每个 session 都在发生的损耗。同理，没读就 Edit 是本地 agent 最典型的破坏性行为，thinking 不可见则用户无法判断模型是否在瞎猜。这 10 项里有 5 项（落盘、读前写保护、thinking、重复提醒、todo 出口）直接卡在这个循环上，属于必需品；另外 5 项（全文检索、会话标题、权限预设、PTC、执行主机）才是增强项。

| 优先级 | 项目 | 理由与依赖 | 预估工作量 | 风险 |
|---|---|---|---|---|
| **P0** | 工具结果落盘 Phase A：cortex 降 `spillFactor` 阈值 + 接入 `SessionSpillWriter`，配置 spill 目录/保留期，并把目录加入 `AllowedReadRoots` | mjt 当前超过约 120KB 的结果直接中间截断、无法取回；但仅接线无效——`spillFactor=8` 意味着只有 >960KB 才落盘，**必须同时把阈值降到内联预算**。**已完成**（cortex `SpillThresholdFactor` + `SecureSessionSpillWriter`，mjt `core/tool_spill.go`） | 1-1.5 天 | 低到中 |
| **P0** | 会话列表元数据索引：`ListSessions` 不再全量反序列化（旁路 JSON，**不引 SQLite**） | 当前对每个 `.json` 全量 `LoadSession` + clone；只需 5 个字段，纯 Go 旁路元数据即可，也是全文检索的前置。**已完成**（`store/session_index.go`） | 1-2 天 | 低 |
| **P1** | 读前写保护：cortex fs observation store + mjt 配置开关 | 当前 `Write` 不检查是否读过，`Edit` 只在“曾读过”时检查 hash；数据安全能力。**已完成**（cortex v1.75.17 `fs/observation.go` + mjt `fs_observation_policy`） | 2-3 天 | 中 |
| **P1** | 会话全文检索：独立索引 + `SearchSessions` + Web 搜索框 | 高价值本地能力；依赖 P0 元数据索引；先做 Web，TUI `/search` 后置。**已完成**（`store/search_index.go` + `GET /api/sessions/search` + Web 侧边栏 snippet 高亮） | 3-5 天 | 中 |
| **P1** | 会话标题生成：fallback + 异步轻量 LLM + 用户改名 pin | mjt 只有手动改名；复用 `lightweightLLMConfig`，不阻塞 turn。**已完成**（`core/title.go` + `config.TitleGeneration` + `POST /api/sessions/:id/title/refresh`） | 1-2 天 | 低到中 |
| **P1** | 重复工具调用提醒：3/5/8 建议 + 保留周期检测 | 现有 `checkLoop` 第 4 次精确重复就停 turn，容易误杀。**已完成**（`core/tool_repeat_reminder.go` + `repeat_reminder_*` 配置键） | 1-2 天 | 中 |
| **P1** | 工具结果落盘 Phase B：head/tail 保留、省略字节数、路径提示、`SkipTools` | 在 Phase A 基础上对齐 harness 的“可恢复预览”体验。**已完成**（cortex v1.75.19 `RetainHeadTail`/`SkipTools`/`NoticeFormatter` + mjt `tool_result_spill_head_tail`/`tool_result_spill_skip_tools`） | 1-2 天 | 中 |
| **P1** | todo 渲染出口：cortex 按 session 分桶 + 返回完整 tasks；mjt 事件 + TUI/Web 清单 | 工具已注册但用户只能看到 JSON；修复 rebuild 丢状态和会话隔离。**已完成**（cortex v1.75.18 + mjt `bea7588`） | 1-2 天 | 低到中 |
| **P1** | thinking 事件透传：mjt emit `thinking_delta` + **调大 OutputBufferSize**，TUI/Web 折叠展示 | cortex 已发 `EventTypeThinking`，mjt 在 `agent_events.go:51-59` 丢弃；透传前必须把 `OutputBufferSize` 从 10 调大否则丢事件。**已完成**（`sessionOutputBufferSize = 256` + `thinking_delta` 全链路 + `show_thinking` 展示开关） | 1 天 | 低到中 |
| **P1** | 权限预设（配置级 + 当前会话切换） | 已有 `readonly/ask/auto/full` 事实预设，缺具名表、默认值和 UI。**已完成**（`config/permission_presets.go` + `core/permission_presets.go` + `GET /api/permission-presets` / `PUT /api/sessions/:id/permission` + WS `set_permission_preset` + `PermissionPresetSwitch` chip） | 2-3 天 | 中 |
| **P2** | 权限预设持久化与完整 UI | 依赖 P1 预设模型；需处理 session JSON 兼容、TUI/Web 同步和确认流程。**已完成**（`store.SessionData.PermissionPreset` + 设置面板 `PermissionPresetsTable` 编辑 / 默认预设 / 跳过确认 + `full` 二次确认弹层） | 2-3 天 | 中 |
| **P2** | 全文检索增强：TUI 全文搜索、workspace scope、thinking 索引、跨进程增量对账 | 依赖 P1 搜索索引与 thinking 持久化决策。**已完成**（`tui/search_panel.go` + `store/search_fold.go` + `Msg.Thinking` + `SearchOptions.Workspace/Timeout` + `store/search_worker.go` 后台防抖 worker） | 2-4 天 | 中 |
| **不做** | 执行主机 / SSH | 超出 local-first 定位，安全面大；cortex execution plane 未接入 in-tree pipeline | 5-10 天 | 高 |
| **不做** | PTC 运行时（`run_code`/TypeScript 工具编排） | mjt 是 Go 单二进制、无 Node 运行时；cortex 无 PTC；成本与风险远高于当前收益 | 4-8 周以上 | 很高 |
| **不做** | 照搬 harness 的 exec-host Node daemon / SSH bootstrap 协议 | 可直接用 SSH 执行 + SFTP，无需在目标机安装 Node daemon | — | 高 |

**建议实施顺序（按“卡住 coding 循环的程度”排，而非按 P0/P1 标签）**

1. ~~**工具结果落盘 Phase A + B（1-1.5 天）**~~ — **已完成**：cortex `SpillThresholdFactor`（mjt 传 1）+ `SecureSessionSpillWriter`，mjt `core/tool_spill.go` 接线 + 启动清理；Phase B（cortex v1.75.19）head/tail 预览 + 省略字节数 + `SkipTools`。`AllowedReadRoots` 写权限副作用已由 cortex 只读 root 修复（写工具照常审批）。
2. ~~**读前写保护（1-2 天）**~~ — **已完成**：cortex `fs/observation.go`（按 ctx sessionID 分桶的 ObservationStore，`NewObserving{Read,Write,Edit}Tool` + `Tools.FsObservationPolicy`），mjt `fs_observation_policy`（默认 true）+ 基础提示词指引。
3. **thinking 透传 + OutputBufferSize 调大（1 天）** — 信任问题；透传前必须把 `OutputBufferSize` 从 10 调大（≥256）否则丢事件。**已完成**。
4. ~~**重复提醒（1-2 天）**~~ — **已完成**（`core/tool_repeat_reminder.go` + `checkLoop` 只保留 period 2-4；`loop_guard_hard_stop` 可回退）。
5. ~~**todo 渲染出口（1-2 天）**~~ — **已完成**（cortex v1.75.18 按 session 分桶 + 快照；mjt `todo` 事件 + TUI/Web 清单）。
6. ~~**会话列表元数据索引（1-2 天，旁路 JSON）**~~ — **已完成**（`store/session_index.go`，`ListSessions` 只做 `ReadDir`+`stat`）。
7. ~~**权限预设（1-2 天）**~~ — **已完成**：`policy/bridge.go` 三处改用会话级 approval mode；预设表 / 每会话持久化 / 设置面板编辑 UI / `full` 二次确认均已落地。
8. ~~**会话标题（1-2 天）**~~ — **已完成**：复用 `lightweightLLMConfig`；Web 会话列表已有「刷新标题」按钮。
9. ~~**全文检索（3-5 天）**~~ — **已完成**：选型定为纯 Go 倒排（trigram + CJK 字符对），未引入 SQLite；`GET /api/sessions/search` + Web 侧边栏 snippet 高亮；P2 增强（TUI `/search`、workspace scope、`thinking` 索引、250ms 查询超时、后台防抖 worker）也已落地。

执行主机/SSH 单独立项；PTC 暂不投入。

**cortex 改动打包建议**：落盘阈值、只读 root、todo 分桶、OutputBufferSize 四项都要动 cortex——建议**打包成一次 cortex 版本升级**，不要零散改。

## 5. 待决事项

1. 从哪一项开始动手（**建议先做「工具结果落盘 Phase A+B 合并」**——它直接卡在 coding 循环上，是最高频的损耗；thinking 透传可与之并行，1 天见效）。
2. `todo` 工具是补齐 TUI/Web 渲染出口，还是从 `builtinToolNames` 移除（**已解决**：选择补齐出口，见 §3.9）。
3. `AllowedReadRoots` 放开 spill 目录写权限是否接受，还是先在 cortex 引入只读 root 概念（**建议后者**：改动小，且避免安全模型退化）。**已解决**：cortex `ExternalPathApprovalTool` 改为只对读工具应用 `extraRoots`，写工具照常审批，`AllowedReadRoots` 不会再顺带放开写权限（见 §3.1）。
4. cortex 改动是否打包成一次版本升级（**建议是**：落盘阈值、只读 root、todo 分桶、OutputBufferSize 四项一起走）。

## 6. 落地时的仓库约定提醒

- 生产 Go 文件 ≤ 800 行；`scripts/file-size-baseline.txt` 只减不增。`tool_dedup.go` 已 769 行、`store/sessions.go` 已 732 行，改动前先确认是否需拆文件。
- 分层：`internal/pkg`(L1) → `internal/config`, `internal/appdto`(L2) → `agent/adapters`(L3) → `internal/app`(L4) → `internal/di`(L5) → `cmd`, `tui`, `frontend`(L6)，不得向上引用；`adapters` 不得 import `core`；`tui` 不得 import `cmd`。
- 新增路由 / WS 消息类型 / 配置键 / 斜杠命令 / 工具 / gate 需同步更新 `docs/dev-map.md` 对应表格；gate 变更需 ADR。
- 触碰 `frontend/src` 后必须 `npm run build` 并提交 `frontend/dist`。
- 并发改动需通过 `-race`；测试用 `httptest`/`t.TempDir`/fake provider，不连网、不依赖 LLM API key。
- 手动运行隔离：`export MAJORTOM_HOME="$(mktemp -d)"`，绑定 `127.0.0.1` 端口 **58787–58799**。
