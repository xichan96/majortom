export interface Attachment { mime_type: string; data: string }
export interface ToolCall { ID?: string; Name?: string; Arguments?: string }
export interface RawMsg {
  Role?: string; role?: string; Content?: string; content?: string
  ToolCalls?: ToolCall[]; ToolCallID?: string; ToolName?: string; IsError?: boolean
  Attachments?: Attachment[]
}
export interface SessionMeta { ID?: string; id?: string; Updated?: string; updated?: string; Turns?: number; turns?: number; Preview?: string; preview?: string }
export interface ModelInfo { provider: string; id: string; context_window?: number; reasoning?: boolean }
export interface NamedInfo { name: string; description?: string }
export interface GoalStep { id?: string; title: string; status?: string; detail?: string }
export interface GoalState {
  goal?: string; status?: string; steps?: GoalStep[]; constraints?: string[]; risks?: string[]
  verification?: string[]; budget_steps?: number; used_steps?: number
}
export interface Ready {
  session_id: string; provider: string; model: string; role: string; approval_mode: string
  data_dir?: string; usage?: string; skills?: NamedInfo[]; roles?: NamedInfo[]; cwd?: string; branch?: string
  prompt_tokens?: number; completion_tokens?: number; context_tokens?: number; context_window?: number
  cost_usd?: number; permission?: string; models?: ModelInfo[]; plan_mode?: boolean; goal?: GoalState | null; agents_running?: number
}
export interface ApprovalReq {
  request_id: string; title: string; device?: string; detail?: string; default_deny?: boolean; allow_remember?: boolean
}
export interface QuestionOption { label: string; description?: string; preview?: string }
export interface QuestionItem { id: string; header?: string; question: string; options?: QuestionOption[]; multiSelect?: boolean; isSecret?: boolean }
export interface QuestionReq { request_id: string; questions: QuestionItem[] }
export interface AgentTask {
  task_id: string; task_name?: string; agent?: string; task?: string; status?: string; progress?: string; output?: string
  error?: string; duration_ms?: number; worktree_path?: string; worktree_branch?: string; diff_stat?: string; changed_files?: string[]
}
export type ToolStatus = 'running' | 'completed' | 'failed'
export type Item =
  | { kind: 'user'; id: string; content: string; attachments?: Attachment[] }
  | { kind: 'assistant'; id: string; content: string; streaming?: boolean }
  | { kind: 'notice'; id: string; content: string; error?: boolean }
  | { kind: 'tool'; id: string; name: string; summary?: string; content?: string; status: ToolStatus }
export interface QueueItem { id: string; text: string; attachments: Attachment[] }
export interface ComposerCommand { key: string; label: string; hint?: string; insert: string }
