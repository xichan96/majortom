/**
 * 界面语言（i18n）核心：默认中文，可选英文。
 *
 * 语言是 `config.toml` 里的 `language` 键（zh / en），由设置界面「通用」分区保存。
 * 界面文案用 `t('中文原文')` 取词条：
 * - 默认语言（zh）直接返回中文原文，不依赖词条表；
 * - 英文查 EN 词条表，缺词条时回落到中文原文，保证界面永远不出现空文案。
 *
 * 语言状态放在模块级变量里，由 App 在拿到设置快照（以及保存后）调用 setLang 更新；
 * 组件渲染时读 t()，因此切换语言后整棵界面在下一次渲染即生效。
 */

export type Lang = 'zh' | 'en'

/** 支持的语言；第一个是默认语言。 */
export const LANGS: Lang[] = ['zh', 'en']
export const DEFAULT_LANG: Lang = 'zh'

/** 语言选项（设置界面用）。 */
export const LANG_OPTIONS: { value: Lang; label: string }[] = [
  { value: 'zh', label: '中文' },
  { value: 'en', label: 'English' },
]

/** 把任意值归一化为受支持的语言；空值 / 未知值回落到默认中文。 */
export function normalizeLang(v: unknown): Lang {
  const s = typeof v === 'string' ? v.trim().toLowerCase() : ''
  return s === 'en' ? 'en' : DEFAULT_LANG
}

let current: Lang = DEFAULT_LANG

/** 当前界面语言。 */
export function getLang(): Lang {
  return current
}

/** 设置界面语言；返回归一化后的值，方便调用方同步状态。 */
export function setLang(v: unknown): Lang {
  current = normalizeLang(v)
  return current
}

/**
 * 取词条：`t('中文原文')`。中文直接返回原文；英文查 EN 表，缺失时回落中文。
 * 需要插值时用 `t('已发现 · {n}', { n: 3 })`。
 */
export function t(zh: string, vars?: Record<string, string | number>): string {
  const raw = current === 'en' ? EN[zh] ?? zh : zh
  if (!vars) return raw
  return raw.replace(/\{(\w+)\}/g, (m, k: string) =>
    k in vars ? String(vars[k]) : m,
  )
}

/**
 * 英文词条表：key 是中文原文，value 是英文译文。
 * 只放界面上真正出现过的文案；新增文案时在用到的地方 `t('中文')` 并在这里补一条。
 */
export const EN: Record<string, string> = {
  // ---------- 通用 ----------
  '（空）': '(empty)',
  '…（已配置，不回显）': '… (configured, not echoed)',
  '（未设置）': '(not set)',
  '（未知）': '(unknown)',
  '待办': 'Todo',
  '刷新': 'Refresh',
  '删除': 'Delete',
  '添加': 'Add',
  '取消': 'Cancel',
  '保存': 'Save',
  '保存中…': 'Saving…',
  '保存并应用': 'Save & apply',
  '放弃': 'Discard',
  '重试': 'Retry',
  '关闭': 'Close',
  '展开': 'Expand',
  '收起': 'Collapse',
  '显示': 'Show',
  '隐藏': 'Hide',
  '复制': 'Copy',
  '已复制': 'Copied',
  '复制{what}': 'Copy {what}',
  '复制这条消息': 'Copy this message',
  '加载中…': 'Loading…',
  '失败': 'Failed',
  '成功': 'Success',
  '进行中': 'Running',
  '已中断': 'Cancelled',
  '未知': 'Unknown',
  '当前': 'Current',
  '默认': 'Default',
  '跟随': 'Follow',
  '跟随模型': 'Follow model',
  '有未保存的修改': 'Unsaved changes',
  '需重启生效：': 'Restart required: ',

  // ---------- App ----------
  '新会话': 'New session',
  '会话 {id}': 'Session {id}',
  '搜索会话…': 'Search sessions…',
  '暂无历史会话': 'No sessions yet',
  '搜索中…': 'Searching…',
  '没有匹配的会话': 'No matching sessions',
  '搜索会话失败': 'Session search failed',
  '仅当前工作目录': 'Current workspace only',
  '收起会话列表': 'Collapse session list',
  '展开会话列表': 'Expand session list',
  '连接中…': 'Connecting…',
  '已连接': 'Connected',
  '重连中…': 'Reconnecting…',
  '连接未就绪，无法发送': 'Connection not ready — cannot send',
  '已删除会话记录': 'Session deleted',
  '已重命名会话': 'Session renamed',
  '已恢复默认名称': 'Default name restored',
  '已复制代码': 'Code copied',
  '欢迎使用 majortom 智能体': 'Welcome to majortom',
  '输入任务开始对话；支持 / 斜杠命令与技能、@ 角色切换、! 直接执行本地 shell，以及图片附件。':
    'Type a task to start. Supports / slash commands and skills, @ role switching, ! local shell, and image attachments.',
  '你': 'You',
  '智能体': 'Agent',
  '附件': 'Attachment',
  '计划模式': 'Plan mode',
  '目标：': 'Goal: ',
  '预算': 'Budget',
  '取消计划': 'Cancel plan',
  '批准并执行': 'Approve & run',
  '工具调用检查器': 'Tool call inspector',
  '右侧面板': 'Right panel',
  '工作区文件 / Trace': 'Workspace files / Trace',
  '工作区文件': 'Workspace files',
  '文件列表': 'File list',
  '工作区文件 / Trace / 定时任务': 'Workspace files / Trace / Scheduled tasks',
  '设置': 'Settings',
  '设置（⌘/Ctrl + ,）': 'Settings (⌘/Ctrl + ,)',
  '切换主题': 'Toggle theme',
  '切换到浅色主题': 'Switch to light theme',
  '切换到深色主题': 'Switch to dark theme',
  '检查当前仓库结构并总结关键模块': 'Inspect this repository and summarize its key modules',
  '查看当前磁盘和进程状态': 'Check current disk and process status',

  // ---------- 会话列表 ----------
  '（无预览）': '(no preview)',
  '{n} 轮': '{n} turns',
  '更多操作': 'More actions',
  '更多操作 {name}': 'More actions for {name}',
  '重命名': 'Rename',
  '确认删除': 'Confirm delete',
  '会话名称': 'Session name',

  // ---------- 审批卡 ----------
  '工具调用需要审批': 'Tool call needs approval',
  '需要你确认：': 'Needs your approval: ',
  '操作': 'Action',
  '智能体想执行这个操作，需要你授权后才会继续。': 'The agent wants to run this and needs your authorization first.',
  '不批准就不会执行': 'Nothing runs without approval',
  '设备：': 'Device: ',
  '该操作默认拒绝，请确认后再允许。': 'This action is denied by default — confirm before allowing.',
  '允许一次': 'Allow once',
  '本次会话允许': 'Allow for session',
  '始终允许': 'Always allow',
  '拒绝': 'Deny',

  // ---------- 用量 ----------
  'Token 用量': 'Token usage',
  'Token 用量：': 'Token usage: ',
  '输入': 'input',
  '输出': 'output',

  // ---------- 提问卡 ----------
  '智能体需要你的回答': 'The agent needs your answer',
  '智能体需要你确认': 'The agent needs your confirmation',
  '（{n} 个问题）': ' ({n} questions)',
  '其他（自由输入）': 'Other (free text)',
  '你的回答': 'Your answer',
  '内容会被掩码显示': 'Content will be masked',
  '直接输入，或选择上面的选项': 'Type here, or pick an option above',
  '跳过': 'Skip',
  '拒绝回答': 'Decline',
  '告诉模型你不想回答这个问题': 'Tell the model you do not want to answer',
  '已提交，等待继续…': 'Submitted, waiting…',
  '提交回答': 'Submit answer',
  '还有 {n} 个问题没有回答': '{n} question(s) still unanswered',
  '用户跳过（未回答）': 'User skipped (unanswered)',

  // ---------- 输入区 ----------
  '帮助': 'Help',
  '显示可用命令': 'Show available commands',
  '项目初始化': 'Project init',
  '分析仓库并生成 .mjt/AGENTS.md': 'Analyze the repo and generate .mjt/AGENTS.md',
  '技能列表': 'Skills',
  '列出可用技能': 'List available skills',
  '角色列表': 'Roles',
  '列出可用角色': 'List available roles',
  '切换模型': 'Switch model',
  '查看或切换模型': 'Show or switch model',
  '切换接口': 'Switch provider',
  '推理强度': 'Reasoning effort',
  '权限画像': 'Permission profile',
  '审批模式': 'Approval mode',
  '子代理': 'Subagents',
  '压缩上下文': 'Compact context',
  '当前配置': 'Current config',
  'key 脱敏': 'API key masked',
  '用量统计': 'Usage',
  '累计 token': 'Cumulative tokens',
  '经验列表': 'Notes',
  '已沉淀经验': 'Saved notes',
  '规则加载': 'Rules',
  '全局/项目规则': 'Global / project rules',
  '项目信任': 'Project trust',
  '切换目录': 'Change directory',
  '查看或切换工作目录': 'Show or change working directory',
  '清空会话': 'Clear session',
  '清空历史上下文': 'Clear history context',
  '目录': 'Directory',
  '工作目录': 'Working directory',
  '切换': 'Switch',
  '上级目录': 'Parent directory',
  '选择工作目录': 'Choose working directory',
  '选择当前目录': 'Use this directory',
  '浏览选择目录…': 'Browse…',
  '取消浏览': 'Cancel browsing',
  '（无子目录）': '(no subdirectories)',
  'prompt / forbidden 需人工确认': 'prompt / forbidden need manual confirmation',
  'allow / prompt 自动执行，forbidden 拒绝': 'allow / prompt run automatically, forbidden denied',
  '排队：': 'Queued: ',
  '移除': 'Remove',
  '输入消息；/ 命令与技能；@ 角色；! 执行 shell…': 'Type a message; / commands & skills; @ roles; ! shell…',
  '切换角色': 'Switch role',
  '审批模式：auto（allow / prompt 自动执行，forbidden 拒绝）· 点击切回 manual':
    'Approval mode: auto (allow / prompt run automatically, forbidden denied) · click to switch back to manual',
  '审批模式：manual（prompt / forbidden 需人工确认）· 点击切到 auto':
    'Approval mode: manual (prompt / forbidden need confirmation) · click to switch to auto',
  '连接未就绪，无法切换审批模式': 'Connection not ready — cannot switch approval mode',
  '连接未就绪，无法切换权限预设': 'Connection not ready — cannot switch permission preset',
  '权限预设：一次切换权限画像与审批模式': 'Permission preset: switch the profile and approval mode together',
  '需确认': 'needs confirmation',
  '未选择角色': 'No role',
  '还没有角色，点击去设置里新建': 'No roles yet — click to create one in settings',
  '在设置里管理角色…': 'Manage roles in settings…',
  '切换审批模式（manual / auto）': 'Switch approval mode (manual / auto)',
  '当前工作目录：{dir}（点击切换）': 'Working directory: {dir} (click to change)',
  '切换工作目录': 'Change working directory',
  '附加图片（可粘贴或拖拽）': 'Attach image (paste or drop)',
  '正在处理附件': 'Processing attachment',
  '附加图片': 'Attach image',
  'Enter 加入队列': 'Enter to queue',
  'Enter 发送 · Shift+Enter 换行': 'Enter to send · Shift+Enter for newline',
  '中断当前任务': 'Stop current task',
  '发送': 'Send',
  '推理': 'reasoning',
  '技能': 'Skill',
  '角色': 'Role',
  '模型': 'Model',
  '绝对路径 或 ~/项目目录': '/absolute/path or ~/project',

  // ---------- 工具调用 ----------
  '参数': 'Arguments',
  '结果': 'Result',
  '失败 · ': 'failed · ',
  '显示全部（共 {n} 行）': 'Show all ({n} lines)',
  '不自动换行': 'Disable wrapping',
  '自动换行': 'Wrap lines',
  '工作轨迹': 'Work trace',
  '收起步骤详情': 'Collapse step details',
  '展开步骤详情': 'Expand step details',
  '收起工作轨迹': 'Collapse work trace',
  '展开工作轨迹': 'Expand work trace',
  '本轮耗时': 'Elapsed this turn',
  '执行中': 'Running',
  '模型思考中…': 'Model is thinking…',
  '正在 {name}': 'Running {name}',
  '{n} 步': '{n} steps',
  '已完成 {n} 步': '{n} steps done',
  '{n} 步失败': '{n} steps failed',
  'tool': 'tool',
  '路径': 'Path',
  '起始行': 'Offset',
  '行数': 'Lines',
  '内容': 'Content',
  '替换': 'Replace',
  '多块': 'Hunks',
  '范围': 'Scope',
  '全部匹配': 'All matches',
  '超时': 'Timeout',
  '后台': 'Background',
  '是': 'yes',
  '说明': 'Description',
  '模式': 'Pattern',
  '关键词': 'Query',
  '包含': 'Include',
  '选项': 'Options',
  '忽略大小写': 'Case-insensitive',
  '提问': 'Question',
  '题目': 'Questions',
  '{n} 个': '{n}',
  '状态': 'Status',
  '步骤': 'Steps',
  '名称': 'Name',
  '任务': 'Task',
  '条数': 'Limit',
  '地址': 'URL',
  '格式': 'Format',
  '提示': 'Prompt',
  '后台任务': 'Background job',
  '时区': 'Timezone',
  'MCP 工具': 'MCP tool',
  '{n} 项': '{n} items',
  'JSON · {n} 条': 'JSON · {n} entries',
  'JSON · {n} 字段': 'JSON · {n} fields',
  '{n} 行 · {size}': '{n} lines · {size}',
  '{from} 行 → {to} 行': '{from} lines → {to} lines',
  '{n} 秒': '{n}s',
  '{n} 毫秒': '{n}ms',
  '{list} 等 {n} 项': '{list} and {n} more',

  // ---------- 设置：外壳 ----------
  '核心': 'Core',
  '模型与 LLM': 'Model & LLM',
  '运行': 'Runtime',
  '权限与审批': 'Permissions & approval',
  '上下文与记忆': 'Context & memory',
  '扩展': 'Extensions',
  'MCP 与 Hooks': 'MCP & Hooks',
  '规则': 'Rules',
  '系统': 'System',
  '通用': 'General',
  '关于': 'About',
  '正在加载设置…': 'Loading settings…',
  '已保存并应用；{keys} 需重启服务后生效': 'Saved and applied; {keys} take effect after a restart',
  '已保存并应用到当前会话': 'Saved and applied to the current session',
  'Esc 关闭 · ⌘/Ctrl + , 打开': 'Esc to close · ⌘/Ctrl + , to open',
  '需重启生效：{keys}': 'Restart required: {keys}',

  // ---------- 设置：通用 ----------
  '对应 {key}。默认中文，可选英文。': 'Maps to {key}. Defaults to Chinese; English is available.',
  '界面语言': 'Interface language',
  '控制界面与回复使用的语言；保存后立即生效。': 'Language used by the UI and replies; takes effect on save.',

  // ---------- 设置：模型 ----------
  '对应 config.toml 顶层键。保存后写入 {path}（0600），当前会话立即切换模型。':
    'Maps to top-level config.toml keys. Saved to {path} (0600); the current session switches model immediately.',
  '思考 关闭': 'thinking off',
  '思考 {level}': 'thinking {level}',
  'key {mask}': 'key {mask}',
  'key 未配置': 'key not configured',
  '连接': 'Connection',
  '决定协议与 base_url 默认值（chat/completions 或 messages）。':
    'Determines the protocol and default base_url (chat/completions or messages).',
  'OpenAI 兼容': 'OpenAI-compatible',
  '已配置': 'configured',
  '未配置': 'not configured',
  '留空回退环境变量 MAJORTOM_API_KEY / OPENAI_API_KEY{extra}。界面不回传明文，只回显掩码；填写后保存才会替换。':
    'Leave empty to fall back to MAJORTOM_API_KEY / OPENAI_API_KEY{extra}. The UI never echoes the raw key, only a mask; fill in and save to replace it.',
  '（当前已由环境变量提供）': ' (currently provided by the environment)',
  '输入新 key 以替换（留空保持不变）': 'Enter a new key to replace (leave empty to keep)',
  '默认模型': 'Default model',
  '或直接输入 model id': 'or type a model id',
  '列表来源：[[models]] 自定义 → model_aliases → 当前模型；provier 的 /models 动态发现缓存在后端。':
    'Sources: [[models]] custom → model_aliases → current model; the provider /models discovery is cached in the backend.',
  '思考模式 reasoning_effort': 'Thinking mode reasoning_effort',
  '开启：按下方档位发送思考参数；「默认」留空交给服务端（部分网关默认开启隐藏思考）。':
    'On: sends the thinking parameter per the level below; "Default" leaves it to the server (some gateways enable hidden thinking by default).',
  '关闭：保存后请求发送 thinking disabled，不产生隐藏思考，响应更快、更省 token。':
    'Off: requests send thinking disabled — no hidden thinking, faster and cheaper.',
  '思考模式': 'Thinking mode',
  '展示思考过程 show_thinking': 'Show thinking process show_thinking',
  '开启：把模型的思考流以折叠的 thinking 块展示；关闭只是不展示，思考文本仍随消息保存并进入搜索索引。自动化/后台会话始终不展示。':
    'On: shows the model reasoning stream as a collapsed thinking block; off only hides it — the reasoning text is still saved with the message and indexed for search. Automated/background runs never show it.',
  '推理强度档位': 'Reasoning effort level',
  'low/medium/high/xhigh 会发送 thinking enabled + budget_tokens；部分网关忽略 budget_tokens，此时效果与「默认」接近。':
    'low/medium/high/xhigh send thinking enabled + budget_tokens; some gateways ignore budget_tokens, making it close to "Default".',
  '高级：上下文窗口与输出预算': 'Advanced: context window & output budget',
  '0 = 跟随模型': '0 = follow model',
  '0 = 使用模型元数据默认值。推理模型可调大到 32768。':
    '0 = use the model metadata default. Reasoning models can go up to 32768.',
  '压缩阈值 = ctx − reserve_tokens。': 'Compaction threshold = ctx − reserve_tokens.',
  '0 = 单轮不限步数（改动需重启）。': '0 = unlimited steps per turn (needs restart).',
  '自定义模型（[[models]]）': 'Custom models ([[models]])',
  '模型别名（model_aliases）': 'Model aliases (model_aliases)',
  '别名': 'Alias',
  '指向（provider/model）': 'Target (provider/model)',
  '添加别名': 'Add alias',
  '测试连接': 'Test connection',
  '用当前 provider / base_url / key 调一次 /models，只验证鉴权与网络，不消耗 token。':
    'Calls /models once with the current provider / base_url / key — checks auth and network only, no tokens consumed.',
  '测试中…': 'Testing…',
  '还没有自定义模型；未登记模型用默认 128k 上下文 / 16k 输出。':
    'No custom models yet; unregistered models use the default 128k context / 16k output.',
  '价格 $/1M': 'Price $/1M',
  '添加模型': 'Add model',

  // ---------- 设置：角色 ----------
  '角色 = 一份 <name>.md（frontmatter + 系统提示词）。切换等价于 /role <name> 或消息前缀 @<name>。':
    'A role is one <name>.md (frontmatter + system prompt). Switching equals /role <name> or the @<name> prefix.',
  '已发现角色 · {n}': 'Discovered roles · {n}',
  '新建角色': 'New role',
  '还没有发现角色。新建一个，或运行时里放 ~/.majortom/roles/<name>.md。':
    'No roles discovered yet. Create one, or place ~/.majortom/roles/<name>.md.',
  '内置': 'built-in',
  '只读': 'read-only',
  '当前角色': 'Current role',
  '设为当前': 'Set current',
  '编辑': 'Edit',
  '编辑角色 · {name}': 'Edit role · {name}',
  '字母数字、连字符、下划线；决定文件名': 'Letters, digits, hyphen, underscore; determines the filename',
  'model（可选）': 'model (optional)',
  '切换该角色时自动切换模型': 'Switch model when this role is selected',
  '逗号分隔': 'Comma separated',
  '工具白名单，支持 mcp__* 前缀通配': 'Tool allowlist; supports the mcp__* prefix wildcard',
  '优先于白名单': 'Takes precedence over the allowlist',
  '系统提示词（正文）': 'System prompt (body)',
  '创建角色': 'Create role',
  '保存角色': 'Save role',
  '源文件预览': 'Source preview',
  '请填写角色名': 'Please enter a role name',
  '请填写系统提示词': 'Please enter a system prompt',
  '已保存角色文件 {path}': 'Saved role file {path}',
  '已删除角色 @{name}': 'Deleted role @{name}',

  // ---------- 设置：技能 ----------
  '只读展示已发现技能（等价 /skills）。目录：$MAJORTOM_SKILLS → ./.majortom/skills → ~/.majortom/skills → ~/.claude/skills…':
    'Read-only view of discovered skills (same as /skills). Directories: $MAJORTOM_SKILLS → ./.majortom/skills → ~/.majortom/skills → ~/.claude/skills…',
  '已发现 · {n}': 'Discovered · {n}',
  '来源': 'Source',
  '（还没有发现技能）': '(no skills discovered yet)',

  // ---------- 设置：权限 ----------
  'manual 会弹审批卡片；auto 下需要审批的调用一律放行（forbidden 拒绝）。':
    'manual shows an approval card; auto lets approval-required calls through (forbidden is denied).',
  'manual（询问用户）': 'manual (ask the user)',
  'auto（无人值守）': 'auto (unattended)',
  '权限画像 permission_profile': 'Permission profile permission_profile',
  '留空则默认 ask。full 等于放行所有工具，谨慎使用。':
    'Empty defaults to ask. full allows every tool — use with care.',
  '默认（ask）': 'default (ask)',
  '按角色覆盖（role_permissions）': 'Per-role overrides (role_permissions)',
  '按工作区覆盖（workspace_permissions）': 'Per-workspace overrides (workspace_permissions)',
  '工作区路径': 'Workspace path',
  '审计日志 audit_log': 'Audit log audit_log',
  '写入 <data_dir>/audit.jsonl，设为 off 关闭（改动需重启）。当前 data_dir：{dir}':
    'Writes <data_dir>/audit.jsonl; set off to disable (needs restart). Current data_dir: {dir}',
  '审计日志': 'Audit log',
  '工具链埋点 telemetry': 'Tool-chain telemetry telemetry',
  '写入 <data_dir>/traces/toolchain.jsonl（改动需重启）。':
    'Writes <data_dir>/traces/toolchain.jsonl (needs restart).',
  '工具链埋点': 'Tool-chain telemetry',

  // ---------- 设置：上下文 ----------
  '对应 max_steps、memory_window、auto_compact、compact_ratio、compress_threshold。其中 max_steps / memory_window / compress_threshold 改动需重启。':
    'Maps to max_steps, memory_window, auto_compact, compact_ratio, compress_threshold. Changes to max_steps / memory_window / compress_threshold need a restart.',
  '自动压缩': 'Auto compaction',
  '上下文占用达到 compact_ratio × context_window 时，把历史中段压成摘要，保留头部锚点与最近对话。':
    'When context usage reaches compact_ratio × context_window, the middle of the history is summarized while the head anchor and recent turns are kept.',
  '{ratio} ≈ {ctx}k 上下文在 ~{at}k 时触发压缩。':
    '{ratio} ≈ compaction triggers at ~{at}k of {ctx}k context.',
  '历史消息条数窗口。': 'History message window.',
  '0 = 按真实 context_window − reserve_tokens 自动计算。':
    '0 = computed from the real context_window − reserve_tokens.',
  '单轮步数上限': 'Steps per turn',
  '0 = 不限制（默认）。': '0 = unlimited (default).',
  '当前运行时：data_dir {dir}': 'Runtime: data_dir {dir}',

  // ---------- 设置：扩展 ----------
  '对应 [[mcp_servers]] 与 [[hooks]]；项目级 MCP 放在 .mjt/.mcp.json（需先 trust）。改动保存后需重启服务生效。':
    'Maps to [[mcp_servers]] and [[hooks]]; project-level MCP lives in .mjt/.mcp.json (requires trust). Changes take effect after a restart.',
  'MCP 服务器': 'MCP servers',
  '添加 server': 'Add server',
  'args（空格分隔）': 'args (space separated)',
  '（未配置 MCP 服务器）': '(no MCP servers configured)',
  '生命周期 Hooks': 'Lifecycle hooks',
  '添加 hook': 'Add hook',
  '（未配置 hook）': '(no hooks configured)',

  // ---------- 设置：规则 ----------
  '对应 .mjt/AGENTS.md 与 .majortom/rules/*.md；只有信任项目后才生效。':
    'Maps to .mjt/AGENTS.md and .majortom/rules/*.md; only takes effect once the project is trusted.',
  '全局规则（AGENTS.md）': 'Global rules (AGENTS.md)',
  '保存在 {path}；随「保存并应用」一起写入。': 'Stored at {path}; written with "Save & apply".',
  '信任当前项目，加载 .mjt/AGENTS.md 与 .majortom/rules/*.md（等价 /trust on）。当前工作区 {root}。':
    'Trust the current project and load .mjt/AGENTS.md and .majortom/rules/*.md (same as /trust on). Current workspace {root}.',
  '项目规则 · {path}': 'Project rules · {path}',
  '已信任并加载': 'Trusted and loaded',
  '已信任，但文件尚不存在': 'Trusted, but the file does not exist yet',
  '未信任，暂不生效': 'Not trusted — inactive',
  '运行 /init 生成': 'Run /init to generate',

  // ---------- 设置：关于 ----------
  '路径与版本信息；配置以文件为准，界面只是它的一个编辑器。':
    'Paths and version info; the config file is the source of truth — this UI is just an editor for it.',
  '配置文件': 'Config file',
  '主目录': 'Home',
  '数据目录': 'Data dir',
  '工作区': 'Workspace',
  '角色目录': 'Roles dir',
  '技能目录': 'Skills dir',
  '版本': 'Version',
  'config.toml 预览（当前草稿；保存后才写入）': 'config.toml preview (current draft; written on save)',

  // ---------- Inspector ----------
  '工具调用与 LLM 阶段时序': 'Tool calls and LLM phase timeline',
  '读取失败': 'Load failed',
  '实时': 'Live',
  '无数据': 'No data',
  '未开启采集': 'Capture off',
  '历史': 'History',
  '读取失败，请重试': 'Load failed, please retry',
  '没有匹配的记录': 'No matching records',
  '暂无调用记录': 'No call records yet',
  '当前未开启采集，暂无调用记录': 'Capture is off — no call records yet',
  '数据不完整（已截断 {n} 条）': 'Incomplete data ({n} entries truncated)',
  '旧格式 trace（已做兼容归一化）': 'Legacy trace format (normalized for compatibility)',
  '当前未开启采集（历史数据）': 'Capture is off (historical data)',
  '数据不完整（会话扫描已截断）': 'Incomplete data (session scan truncated)',
  '总耗时': 'Total',
  '工具 / MCP': 'Tool / MCP',
  '审批等待': 'Approval wait',
  '峰值并发': 'Peak concurrency',
  '选择回合': 'Select turn',
  '导出当前回合': 'Export current turn',
  '导出格式': 'Export format',
  '导出 JSON': 'Export JSON',
  '导出 Markdown': 'Export Markdown',
  '调用追踪': 'Trace',
  '关闭 Trace': 'Close Trace',
  '会话 {id} · 工具调用与 LLM 阶段时序': 'Session {id} · tool calls and LLM phase timeline',
  '筛选': 'Filter',
  '搜索工具 / 目标 / 参数…': 'Search tool / target / args…',
  '搜索调用': 'Search calls',
  '全部': 'All',
  '慢工具 >1s': 'Slow >1s',
  '概览': 'Overview',
  '选择一条记录查看参数、结果与耗时拆解': 'Select a record to inspect its args, result and timing breakdown',
  '返回列表': 'Back to list',
  '详情标签': 'Detail tabs',
  '复制当前内容': 'Copy current content',
  '类型': 'Type',
  '开始': 'Start',
  '耗时': 'Duration',
  '耗时拆解': 'Timing breakdown',
  '无阶段数据': 'No phase data',
  '附加信息': 'Additional info',
  '结束': 'End',
  '大小 / 用量': 'Size / usage',
  '输入 tokens': 'Input tokens',
  '输出 tokens': 'Output tokens',
  '历史记录缺少回合标识，无法关联{what}': 'History lacks a turn id — cannot link {what}',
  '历史已裁剪，无法关联{what}': 'History was trimmed — cannot link {what}',
  '未记录{what}': '{what} not recorded',
  '目标': 'Target',
  '大小': 'Size',
  '调用列表': 'Call list',
  '拖拽调整尺寸，双击恢复默认': 'Drag to resize, double-click to reset',
  '拖拽调整 Trace 宽度': 'Drag to resize Trace width',
  '拖拽调整 Trace 高度': 'Drag to resize Trace height',
  '生成': 'Generate',
  '首字 TTFT': 'TTFT',
  '流式生成': 'Streaming',
  '策略评估': 'Policy check',
  '前置等待': 'Pre-wait',
  '执行': 'Execute',
  '调度 / 回传': 'Dispatch / return',
  '等待审批': 'Waiting for approval',
  '第 {n} 次请求': 'request #{n}',
  'majortom Trace 导出': 'majortom Trace export',
  '当前回合': 'current turn',
  '会话：': 'Session: ',
  '回合：': 'Turn: ',
  '状态：': 'Status: ',
  '开始：': 'Start: ',
  '结束：': 'End: ',
  '无': 'none',
  '导出时间：': 'Exported: ',
  '注意：旧格式 trace（已做兼容归一化）': 'Note: legacy trace format (normalized for compatibility)',
  '注意：数据已截断（丢弃 {n} 条）': 'Note: data truncated ({n} entries dropped)',
  '注意：会话扫描已截断': 'Note: session scan truncated',
  '统计': 'Statistics',
  '指标': 'Metric',
  '值': 'Value',
  '详情': 'Details',
  '（实时临时行）': ' (live provisional row)',
  '未记录': 'not recorded',

  // ---------- API 错误 ----------
  '加载会话失败': 'Failed to load sessions',
  '创建会话失败': 'Failed to create session',
  '加载调用轨迹失败': 'Failed to load call trace',
  '删除会话失败': 'Failed to delete session',
  '重命名会话失败': 'Failed to rename session',
  '加载设置失败': 'Failed to load settings',
  '保存设置失败': 'Failed to save settings',
  '测试连接失败': 'Connection test failed',
  '保存角色失败': 'Failed to save role',
  '删除角色失败': 'Failed to delete role',
  '仅支持图片文件': 'Only image files are supported',
  '图片太大了（超过 25MB），请先压缩': 'Image is too large (>25MB) — please compress it first',
  '浏览器不支持图片处理': 'This browser cannot process images',
  '图片太大，压缩后仍超过上限，请换一张': 'Image is still too large after compression — try another one',

  // ---------- 定时任务 ----------
  '定时任务': 'Scheduled tasks',
  '新建任务': 'New task',
  '例如：每日备份': 'e.g. nightly backup',
  '脚本执行': 'Script',
  '智能体执行': 'Agent task',
  '调度（cron 5 段）': 'Schedule (5-field cron)',
  '超时（秒）': 'Timeout (seconds)',
  '启用': 'Enabled',
  '已启用': 'Enabled',
  '已停用': 'Disabled',
  '脚本': 'Script',
  '指令': 'Instruction',
  '给智能体的任务描述': 'What the agent should do',
  '轮数上限': 'Max steps',
  '模型（可选）': 'Model (optional)',
  '会话 ID（留空 = 一次性会话）': 'Session ID (empty = throwaway session)',
  '立即运行': 'Run now',
  '运行记录': 'Run history',
  '暂无定时任务': 'No scheduled tasks',
  '暂无运行记录': 'No runs yet',
  '已跳过': 'Skipped',
  '运行中': 'Running',
  '加载定时任务失败': 'Failed to load scheduled tasks',
  '创建定时任务失败': 'Failed to create scheduled task',
  '更新定时任务失败': 'Failed to update scheduled task',
  '删除定时任务失败': 'Failed to delete scheduled task',
  '触发定时任务失败': 'Failed to trigger scheduled task',
  '加载运行记录失败': 'Failed to load run history',

  // ---------- 补充词条 ----------
  '自定义': 'custom',
  '显示名': 'Label',
  '添加预设': 'Add preset',
  '（还没有权限预设）': '(no permission presets yet)',
  '具名权限预设（permission_presets）': 'Named permission presets (permission_presets)',
  '预设把权限画像与审批模式捆绑成一个可切换的名字；内置 ro / ask / auto / yolo，同名行覆盖内置预设，新行追加。':
    'A preset bundles a permission profile with an approval mode under one switchable name; ro / ask / auto / yolo are built in, a row with the same name overrides it and a new name is appended.',
  '默认预设 default_permission_preset': 'Default preset default_permission_preset',
  '新会话未指定预设时使用它；留空则跟随上面的权限画像 + 审批模式（默认 ask）。':
    'Used when a new session has no preset of its own; empty follows the permission profile + approval mode above (default ask).',
  '跟随权限画像': 'Follow the permission profile',
  '跳过预设确认 permission_skip_confirmations': 'Skip preset confirmation permission_skip_confirmations',
  '开启后切到需确认的预设（如 full）不再弹确认。':
    'When on, switching to a preset that needs confirmation (such as yolo) no longer asks.',
  '跳过预设确认': 'Skip preset confirmation',
  '确认切换到 {name}？': 'Switch to {name}?',
  '确认切换到 {name}': 'Confirm switching to {name}',
  '确认切换': 'Switch',
  '该预设会放行所有工具调用，请确认当前工作区可以承受。':
    'This preset allows every tool call — make sure the current workspace can take it.',
  '刷新标题': 'Refresh title',
  '刷新会话标题失败': 'Failed to refresh the session title',
  '已刷新会话标题': 'Session title refreshed',
  '标题未变（用户自定义的标题不会被覆盖）': 'Title unchanged (a user-set title is not overwritten)',
}
