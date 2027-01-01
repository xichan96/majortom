export interface Attachment { mime_type: string; data: string }
// Arguments is json.RawMessage on the Go side: the JSON payload arrives either as a raw string
// or as an already-decoded object depending on the producer.
export interface ToolCall { ID?: string; Name?: string; Arguments?: string | Record<string, unknown> }
export interface RawMsg {
  Role?: string; role?: string; Content?: string; content?: string
  ToolCalls?: ToolCall[]; ToolCallID?: string; ToolName?: string; IsError?: boolean
  Attachments?: Attachment[]
  /** 回合标识（32 位 hex）；旧会话历史没有，不猜测归属。 */
  TurnID?: string; turn_id?: string
}
export interface SessionMeta { ID?: string; id?: string; Updated?: string; updated?: string; Turns?: number; turns?: number; Preview?: string; preview?: string; Title?: string; title?: string }
/** 会话全文检索命中（docs/designs/harness-borrowing.md §3.2 P1）。 */
export interface SearchHighlight { start: number; end: number }
export interface SearchHit {
  session_id: string; title?: string; preview?: string; updated?: string
  field: string; snippet: string; highlight?: SearchHighlight[]; score: number
}
export interface SearchResult { query: string; fields: string[]; hits: SearchHit[]; total: number; complete: boolean }
export interface ModelInfo { provider: string; id: string; context_window?: number; reasoning?: boolean }
export interface NamedInfo { name: string; description?: string }
export interface GoalStep { id?: string; title: string; status?: string; detail?: string }
export interface TodoTask { id: string; content: string; active_form?: string; state?: string }
export interface TodoState { tasks: TodoTask[]; count?: number }
export interface GoalState {
  goal?: string; status?: string; steps?: GoalStep[]; constraints?: string[]; risks?: string[]
  verification?: string[]; budget_steps?: number; used_steps?: number
}
export interface Ready {
  session_id: string; provider: string; model: string; role: string; approval_mode: string
  data_dir?: string; usage?: string; skills?: NamedInfo[]; roles?: NamedInfo[]; cwd?: string; branch?: string
  prompt_tokens?: number; completion_tokens?: number; context_tokens?: number; context_window?: number
  cost_usd?: number; permission?: string; models?: ModelInfo[]; plan_mode?: boolean; goal?: GoalState | null; agents_running?: number
  /** 会话持久化的待办清单（docs/designs/harness-borrowing.md §3.9），重连时恢复。 */
  todo?: TodoState | null
  /** 当前会话生效的权限预设（ro / ask / auto / yolo / 自定义名 / custom）。 */
  permission_preset?: string
  /** 可选的权限预设表（内置 + 配置覆盖）。 */
  permission_presets?: PermissionPreset[]
  permission_skip_confirmations?: boolean
  /** 该会话当前正在跑的回合 id（空 = 空闲）。刷新页面后据此保留流式状态。 */
  active_turn_id?: string
}

/** 连接建立时服务端告知“该会话仍在跑一个回合”，用于刷新页面后重建流式状态。 */
export interface TurnActive {
  type: 'turn_active'; session_id?: string; turn_id?: string; turn?: number
  started_at_us?: number
  /** 该回合已经产出的助手正文（重放用）。 */
  content?: string
}

/** 具名权限预设：把权限画像与审批模式捆绑在一起。 */
export interface PermissionPreset {
  name: string; profile: string; approval_mode: string
  label?: string; description?: string; requires_confirmation?: boolean
}
export interface ApprovalReq {
  request_id: string; title: string; device?: string; detail?: string; default_deny?: boolean; allow_remember?: boolean
  /** 关联的工具调用 id（用于 Inspector 实时审批行与阶段归属）。 */
  call_id?: string; turn_id?: string
}
export interface QuestionOption { label: string; description?: string; preview?: string }
export interface QuestionItem { id: string; header?: string; question: string; options?: QuestionOption[]; multiSelect?: boolean; isSecret?: boolean }
export interface QuestionReq { request_id: string; questions: QuestionItem[] }
export interface AgentTask {
  task_id: string; task_name?: string; agent?: string; task?: string; status?: string; progress?: string; output?: string
  error?: string; duration_ms?: number; worktree_path?: string; worktree_branch?: string; diff_stat?: string; changed_files?: string[]
}
export type ToolStatus = 'running' | 'completed' | 'failed'
export type ToolItem = {
  kind: 'tool'; id: string; name: string; summary?: string; args?: string; content?: string
  status: ToolStatus
  /** 客户端收到 tool_call / tool_result 的时间戳，用于轨迹耗时；历史回放没有 */
  startedAt?: number
  endedAt?: number
  /** 回合标识：与 Inspector trace 按 `(turnId, callId)` 精确关联；旧历史没有 */
  turnId?: string
}
export type Item =
  | { kind: 'user'; id: string; content: string; attachments?: Attachment[] }
  | { kind: 'assistant'; id: string; content: string; streaming?: boolean }
  | { kind: 'thinking'; id: string; content: string; streaming?: boolean }
  | { kind: 'notice'; id: string; content: string; error?: boolean }
  | ToolItem
export interface QueueItem { id: string; text: string; attachments: Attachment[] }
export interface ComposerCommand { key: string; label: string; hint?: string; insert: string }

// ---------- 设置（居中模态） ----------
export interface MCPServerConfig { name: string; command: string; args?: string[] }
export interface HookConfig { name: string; event: string; command: string; timeout_seconds?: number; fail_closed?: boolean }
export interface ModelConfig {
  provider: string; model: string; context_window?: number; max_output?: number
  reasoning?: boolean; input_price?: number; output_price?: number
}
export interface SettingsPayload {
  provider: string; base_url: string
  /** 只写：填写后保存才会替换 config.toml 里的 key；GET 响应里不存在。 */
  api_key?: string
  api_key_set: boolean; api_key_mask: string; api_key_env_fallback: boolean
  model: string; reasoning_effort: string
  /** 展示开关：是否把模型的 thinking 流转发到界面（默认 true）。 */
  show_thinking?: boolean
  context_window: number; max_tokens: number; reserve_tokens: number; max_steps: number
  memory_window: number; compress_threshold: number; auto_compact: boolean; compact_ratio: number
  models: ModelConfig[]; model_aliases: Record<string, string>
  approval_mode: string; permission_profile: string
  /** 生效的预设表（内置 + 配置覆盖），设置面板里展示与编辑。 */
  permission_presets?: PermissionPreset[]; default_permission_preset?: string
  permission_skip_confirmations?: boolean
  role_permissions: Record<string, string>; workspace_permissions: Record<string, string>
  mcp_servers: MCPServerConfig[]; hooks: HookConfig[]
  audit_enabled: boolean; telemetry_enabled: boolean
  /** 界面语言：zh（默认）/ en。 */
  language: string
}
export interface RoleEntry {
  name: string; description?: string; model?: string; principle?: string; skills?: string[]
  allow_tools?: string[]; deny_tools?: string[]; prompt?: string; path?: string
  builtin: boolean; active: boolean; editable: boolean
}
export interface SkillEntry { name: string; description?: string; path?: string }

/** 可浏览的文件根目录（majortom home / 当前 workspace）。 */
export interface FileRoot { id: string; name: string; path: string }
/** 目录列表里的一行。 */
export interface FileEntry { name: string; path: string; is_dir: boolean; size: number; modified?: number }
/** `/api/files/list` 响应。 */
export interface FileListing { root: string; path: string; entries: FileEntry[] }
/** `/api/files/read` 响应。 */
export interface FileContent { root: string; path: string; name: string; content: string; size: number; truncated?: boolean }
/** `/api/files/changes` 里的一条已修改文件。 */
export interface ChangedFile {
  path: string; name: string; status: string
  additions?: number; deletions?: number; binary?: boolean
}
/** `/api/files/changes` 响应（工作区 git 变更列表）。 */
export interface FileChanges {
  is_git_repo: boolean; repo_root?: string; head?: string
  files: ChangedFile[]
}
/** `/api/files/diff` 响应：HEAD 全文 + 工作区全文（整文件，不是 unified patch）。 */
export interface FileDiff {
  root: string; path: string; name: string
  is_git_repo: boolean; repo_root?: string; head?: string
  original: string; current: string
  added?: boolean; deleted?: boolean; changed: boolean; truncated?: boolean
}
export interface RulesInfo {
  trusted: boolean; project_root: string; global_path: string; global_content: string
  project_path: string; project_content: string; untrusted?: string[]
}
export interface SettingsSnapshot {
  settings: SettingsPayload; config_path: string; home: string; data_dir: string
  workspace: string; version: string; roles: RoleEntry[]; skills: SkillEntry[]; rules: RulesInfo
}
export interface SettingsSaveResponse {
  saved: boolean; applied?: string[]; restart_required?: string[]; config_path: string
  snapshot: SettingsSnapshot
}
export interface SkillInstallTarget { key: string; path: string; label: string }
export interface RoleDraft {
  name: string; description: string; model: string; principle: string; skills: string[]
  allow_tools: string[]; deny_tools: string[]; prompt: string
}
