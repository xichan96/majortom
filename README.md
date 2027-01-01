# majortom

A standalone, local-first coding agent. It runs on your machine, keeps its state in `~/.majortom`,
and talks to whichever OpenAI-compatible or Anthropic endpoint you point it at.

- **Role packs + skills** — switch persona and tool allow/deny lists with `@<role>` or `/role`.
- **Tool-call approval policies** — `manual` / `auto` modes plus permission profiles (`ro` / `ask` / `auto` / `yolo`). In auto mode / the `auto` profile, prompt commands and writes are judged by a lightweight LLM permission classifier (`allow` / `ask` / `deny`) before running.
- **Local, network and MCP tools** — Bash, file tools, web search/fetch, `memory`, `update_plan`, stdio MCP servers.
- **Read-only subagents** — `delegate_to_agent` fans work out without giving away write access.
- **Message queueing and automatic context compaction** — long sessions stay within the window.
- **Three front ends** — an inline TUI, a plain-text REPL, and a Gin HTTP/WebSocket service with a React web console.
- **Tool-chain tracing** — every turn writes spans you can inspect in the web Inspector or with `majortom trace`.

The agent runtime is built directly on top of cortex's session/factory pipeline.

## Build and quick start

```bash
go build -o bin/majortom ./cmd/server
./bin/majortom init          # generate a sample config at ~/.majortom/config.toml
./bin/majortom               # interactive TUI
./bin/majortom "check disk usage"   # one-shot
```

Subcommands:

| Command | What it does |
|---|---|
| `majortom [options] [task]` | interactive TUI, or run `task` once |
| `majortom serve [--listen :8787]` | start the web service (HTTP + WebSocket, console at `/`) |
| `majortom tui [--server URL] [--session ID]` | TUI client attached to a running web service |
| `majortom local [args]` | plain-text REPL / local CLI mode |
| `majortom init [--force]` | write a sample config to `~/.majortom/config.toml` |
| `majortom config` | show the effective config (key masked) |
| `majortom notes [kind]` | list locally stored operational notes |
| `majortom trace [--turns N] [--session ID]` | show the tool-chain profile (latest 5 turns by default) |
| `majortom eval [--dir DIR] [--name X] [--tag X] [--live] [--json] [--report FILE] [--baseline FILE]` | run deterministic harness eval scenarios (scripted model, temp HOME; `--live` uses the configured model) |

Common options: `--provider openai|anthropic`, `--base-url URL`, `--model NAME`, `--max-steps N`,
`--approval-mode manual|auto`, `--config FILE`, `--data-dir DIR`, `--yes`, `--plain`, `--version`, `-h`.

Environment variables: `MAJORTOM_PROVIDER`, `MAJORTOM_BASE_URL`, `MAJORTOM_API_KEY`, `MAJORTOM_MODEL`,
`MAJORTOM_CONFIG`, `MAJORTOM_DATA_DIR`, `MAJORTOM_HOME`, `MAJORTOM_LISTEN`, `MAJORTOM_SERVER`,
`MAJORTOM_SKILLS`, `MAJORTOM_ROLES`, `MAJORTOM_APPROVAL_MODE`, `MAJORTOM_APPROVAL_RULES`,
`MAJORTOM_TELEMETRY=off` (disable tracing), `MAJORTOM_TRUST_PROJECT=1` (trust the current project).
When `MAJORTOM_API_KEY` is unset it falls back to `OPENAI_API_KEY` or `ANTHROPIC_API_KEY`.

## Configuration

`~/.majortom` is created automatically on first run (override with `MAJORTOM_HOME`):

```
~/.majortom/
├── config.toml       configuration (model, provider, api_key, approval mode, ...)
├── AGENTS.md         global rules (rules/*.md is also supported)
├── skills/           user skills (one <name>/SKILL.md per skill)
├── agents/           custom roles (<name>.md or <name>/role.md)
├── rules/            extra global rules (*.md)
├── hooks/            lifecycle hook scripts
├── extensions/       out-of-process extension packages (<name>/cortex-plugin.json)
├── sessions/         session logs and history
├── traces/           tool-chain spans (toolchain.jsonl)
├── hosts/            host profiles
├── runbooks/         operational runbooks
├── incidents/        incident records
└── corrections/      correction records
```

Frequently used `config.toml` keys: `provider`, `base_url`, `api_key`, `model`, `models`, `model_aliases`,
`max_steps`, `approval_mode`, `permission_profile`, `permission_presets`, `default_permission_preset`,
`permission_skip_confirmations`, `role_permissions`, `workspace_permissions`,
`auto_compact`, `compact_ratio`, `loop_judge`, `loop_judge_model`, `permission_classifier`,
`permission_classifier_model`, `permission_classifier_on_error`, `permission_classifier_deny_streak`,
`permission_classifier_deny_window`, `bash_timeout_seconds`, `bash_max_timeout_seconds`,
`loop_guard_repeats`, `loop_guard_period`, `loop_guard_hard_stop`,
`repeat_reminder_thresholds`, `repeat_reminder_include`, `repeat_reminder_exclude`,
`repeat_reminder_restart_after`, `background_task_enabled`,
`background_task_max_concurrent`, `background_task_max_concurrent_global`,
`background_task_default_timeout_seconds`, `background_task_max_timeout_seconds`,
`background_task_max_steps`, `background_task_wait_max_ms`,
`background_task_allow_full_permission`, `background_task_max_output_chars`,
`background_task_retention_count`, `background_task_retention_days`,
`background_task_queue`, `background_task_max_retries`, `background_task_worktree`,
`background_shell_timeout_seconds`, `background_shell_max_timeout_seconds`,
`background_notify_enabled`, `extensions` (`[[extensions]]`: name, path, enabled, env, timeout_seconds, approve_tools), `context_window`, `max_tokens`,
`reasoning_effort`, `show_thinking`, `audit_log`, `telemetry`, `trust_project`, `language`, `hooks`, `[[mcp_servers]]`.

Tool output that exceeds the per-result budget (~120KB) is written to a session-private file under
`<data_dir>/tool-results/` and the model gets a path hint instead of a middle-truncated body, so it can
read the rest back with `Read`/`Grep`. `tool_result_spill` (default true) toggles it,
`tool_result_spill_dir` overrides the directory, and `tool_result_spill_retention_days` (default 7)
controls how long spilled files are kept before startup cleanup removes them. With
`tool_result_spill_head_tail` (default true) the model keeps a head/tail preview of the output plus
the omitted byte count and the spill path, and `tool_result_spill_skip_tools` (default
`read`, `glob`, `grep`) lists tools whose output is never spilled because it can be re-read.

`Write`/`Edit` require the session to have read the target file first: overwriting a file the
session never read is refused, and so is an edit onto content that changed after the read (re-read,
then retry). `fs_observation_policy` (default true) toggles this guard.

`show_thinking` (default true) forwards the model's reasoning stream to the TUI and the web
console as collapsed `thinking_delta` events. It is a display-only switch: the reasoning text is
still persisted with the message and indexed for search. Automated/background runs never forward
it, and `reasoning_effort` is the separate request-side switch that decides whether the model
thinks at all.

Repeating the exact same tool call is advised, not blocked: at the 3rd, 5th and 8th identical call in
a row the model gets a reminder appended to its context (`repeat_reminder_thresholds`, default
`[3, 5, 8]`). `repeat_reminder_exclude` (default `todo`, `update_plan`) lists tools that are
transparent to the chain, and `repeat_reminder_restart_after` (default `job_output`,
`background_task`, `question`) resets it on success. The cycle guard now only handles multi-call
cycles (A-B-A-B); set `loop_guard_hard_stop = true` to restore stopping the turn on an exact repeat.

Session titles are generated asynchronously after a turn: the deterministic fallback (the first
user message preview) is written immediately, then a lightweight model call upgrades it. `title_generation`
(default true) toggles it, `title_model` overrides the model (empty = current model), and
`title_max_input_bytes` / `title_max_output_tokens` / `title_timeout_seconds` bound the request.
A manual rename pins the title and no generated title overwrites it; scheduled and subagent
sessions are skipped.

`language` selects the UI language: `zh` (default) or `en`. It is also editable under
设置 → 通用 in the web console. The web console ships a small i18n layer
(`frontend/src/i18n.ts`): components call `t('中文原文')`, which returns the Chinese text for
`zh` and looks the string up in the `EN` table for `en` (missing entries fall back to Chinese).
Switch the language in the console and the whole UI re-renders on the next paint — no restart.

Project-level rules live in `.mjt/AGENTS.md` (or a root `AGENTS.md`) or `.majortom/rules/*.md` at the
project root.

### Lifecycle hooks

`[[hooks]]` entries run a shell command at a lifecycle node; the payload is passed as JSON on stdin
and the hook may print `{"block":true,"reason":"..."}` / `{"allow":true}` on stdout. Every hook
also gets `MAJORTOM_HOOK_EVENT`, `MAJORTOM_HOOK_NAME` and `MAJORTOM_HOOK_SESSION_ID` in its
environment, and the JSON payload carries `session` / `session_id`.

Decision hooks (their result changes the flow; `fail_closed` blocks on error):

| event | when |
|---|---|
| `before_tool` | before a shell command runs (a block denies it) |
| `after_tool` | after a tool call returns (result and error) |
| `before_approval` | before an approval is requested (block denies, allow auto-approves) |

Notification hooks (observability only — run in the background, `block`/`allow` and `fail_closed`
are ignored, and a slow or failing script never delays the turn):

| event | when |
|---|---|
| `session_start` | a session starts a turn / is resumed |
| `session_end` | the runtime is closed |
| `turn_start` | a turn begins (`turn_id`, `ordinal`, `input`) |
| `turn_end` | a turn finished normally (`turn_id`, `outcome`) |
| `turn_error` | a turn ended with an error/cancel (`turn_id`, `outcome`, `reason`) |
| `approval_waiting` | an approval is about to wait for the user (`title`, `device`, `detail`) |
| `plan_awaiting_approval` | a plan was submitted and awaits `/plan approve` (`goal`, `plan`) |
| `goal_completed` | the goal status became `completed` (`goal`, `plan`) |
| `question_waiting` | the agent is waiting for an answer to `question` |

Example:

```toml
[[hooks]]
name = "notify-turn-end"
event = "turn_end"
command = "~/.majortom/hooks/notify.sh"
timeout_seconds = 5
```

## Tools

Generic built-in tools (provided by cortex): `Bash`, `Read`/`Write`/`Edit`/`Glob`/`Grep`,
`WebSearch`/`WebFetch`, `skill`, `todo`, `question`, `job_output`/`job_kill`.

majortom adds: `memory` (local experience/preferences), `update_plan` (goals and plans), `get_time`,
`delegate_to_agent` (read-only subagent), `schedule_task` (create cron tasks from a turn; only when the
web service's scheduler is running), and `mcp__*` (stdio MCP servers).

MCP servers come from `[[mcp_servers]]` in `~/.majortom/config.toml` plus the project-level
`.mjt/.mcp.json` (`{"mcpServers": {"<name>": {"type": "stdio", "command": "...", "args": [...]}}}`).
The project file spawns a repository-controlled command, so it only loads when the project is trusted
(`/trust on`); a `config.toml` server with the same name wins.

## Role packs and skills

Role directories: `~/.majortom/agents/<role>/role.md` (or a single-file `<name>.md`), `~/.majortom/roles`,
`./.majortom/agents`, `./.claude/agents`, `~/.claude/agents`. Directory-based roles may ship their own
`skills/` directory.

```markdown
---
name: ops
description: operations
skills: ops-cli, nginx-troubleshoot
allow_tools: Read, Glob, Grep, Bash, memory, skill, delegate_to_agent
deny_tools: Write
memory_namespace: ops
model: doubao
---
You are ...
```

Switch roles: type `@<role> [task]` or `/role <role>`; `/roles` lists available roles.
Skills can also be placed in `~/.majortom/skills`, `~/.claude/skills`, `./.claude/skills`,
`./.majortom/skills`, `$MAJORTOM_SKILLS`. Invoke one with `/<skill> <task>` or `/skill <name> <task>`.

Extensions are out-of-process tools following the cortex plugin protocol (a directory with
`cortex-plugin.json` under `~/.majortom/extensions/<name>/` or, for trusted projects only,
`./.mjt/extensions/<name>/`). They are exposed to the model as `ext__<name>__<tool>` and require
manual confirmation by default; grant specific tools with `approve_tools` in `[[extensions]]`
(or disable a package with `enabled = false`). `/extensions` lists loaded packages and tools;
see `docs/internals/extensions.md`.

Running `/init` in the interactive UI makes the agent analyze the current repository and generate/update
the project rules file `.mjt/AGENTS.md` (root `AGENTS.md` is still read when present). Project rules are
loaded only after `/trust on`; `/rules` shows what was loaded.

## Interactive commands

Supported by the TUI, the plain-text REPL and the web console composer:

| Command | What it does |
|---|---|
| `/help` | show help |
| `@<role> [task]` | switch role and run the task |
| `/roles`, `/role [name]` | list roles / show or switch the current role |
| `/skills`, `/skill <name> <task>` | list skills / invoke a skill |
| `/extensions` | list installed extensions and their tools |
| `/model [model]`, `/provider [name] [model]` | show or switch model / provider |
| `/permission [ro\|ask\|auto\|yolo\|<preset>]` | show the presets or switch the permission preset / profile |
| `/mode [manual\|auto]` | show or switch the approval mode |
| `/policy` | show the approval policy and rules |
| `/rules`, `/trust [on\|off]` | show loaded rules and trust status / trust the project |
| `/tools` | list available tools |
| `/plan [status\|show\|on\|off\|approve\|cancel]` | plan mode and goals |
| `/reasoning [off\|low\|medium\|high\|xhigh]` | reasoning effort |
| `/compact [focus]` | manually compact conversation history |
| `/agents` | open the subagent tasks panel |
| `/cd [dir]` | show or switch the working directory (`/cwd` is an alias) |
| `/init` | analyze the project and generate/update `.mjt/AGENTS.md` |
| `/resume [index\|session id]` | list or resume previous sessions |
| `/search [query]` | full-text search across saved sessions (enter on a hit resumes it) |
| `/notes` | list stored operational notes |
| `/usage` | show cumulative token usage |
| `/trace` | show the previous turn's tool-chain profile |
| `/config` | show the current config (key masked) |
| `/attach <image path>`, `/detach [all]` | attach or drop image attachments |
| `/copy` | copy the last assistant reply to the clipboard |
| `/theme [tokyo\|amber\|light]`, `/mouse [on\|off]` | TUI appearance and mouse capture |
| `/clear` | clear the current conversation context (notes are untouched) |
| `/exit` | quit |

## Working directory

The agent starts in the process working directory (the directory you launched it from), which is what
the `Bash` tool runs in and what relative `Read` / `Write` / `Edit` / `Glob` / `Grep` paths resolve
against.

Switch it without restarting:

- Web console: click the directory chip (📁) on the left of the composer bar, type a path or pick the
  parent / a recently used directory.
- TUI / web / plain REPL: `/cd <dir>` (no argument shows the current directory; `/cwd` is an alias).

A relative path resolves against the current directory and `~` expands to your home directory; the
directory must already exist. Switching refreshes everything that depends on the directory — project
rules (`/rules`), project skills and roles, the workspace permission override, hooks — and MCP servers
are reconnected on the next launch. The choice is stored on the session (`workspace` in
`sessions/<id>.json`), so reconnecting or resuming that session restores the same directory; a directory
that no longer exists falls back to the launch directory.

## Web service and web console

```bash
./bin/majortom serve --listen :8787                # HTTP + WebSocket, web console at /
./bin/majortom tui --server http://127.0.0.1:8787  # TUI client (latest session by default, or --session)
go build -o bin/majortom-desktop ./cmd/desktop     # native desktop shell
```

The desktop shell serves the same Gin engine on a loopback-only, kernel-assigned port and opens a
1280×860 main window. See [docs/adr/0003-desktop-shell-mygo.md](docs/adr/0003-desktop-shell-mygo.md).

The server owns the agent runtime, sessions, roles/skills, approval policy, memory and tools. Both the
web UI and the TUI are WebSocket clients. Once a session is open in the web UI, a TUI attached to the
same `--session` sees the same context and streamed output.

The web console's **Settings** modal edits the same `config.toml` keys: the permission section shows the
effective `permission_presets` table (built-in `ro/ask/auto/yolo` plus your overrides — a row with a
built-in name overrides it, a new name is appended), the `default_permission_preset` a new session starts
with, and `permission_skip_confirmations` for skipping the confirmation a preset marked
`requires_confirmation` (the built-in `yolo`) would otherwise ask for. Switching to such a preset in the
composer chip asks for confirmation inline before the change is sent. The sidebar's session menu has a
**Refresh title** action that calls `POST /api/sessions/{id}/title/refresh`; a user-pinned title is left
alone.

HTTP routes:

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/healthz` | health check |
| `GET` | `/api/sessions` | list sessions |
| `GET` | `/api/sessions/search?q=&fields=&limit=&workspace=` | full-text search over persisted sessions (`fields` defaults to `title,prompt,response,tool-call`, add `thinking` to search reasoning; `workspace=current` scopes to the runtime's working directory; hits carry a snippet with UTF-16 highlight ranges; `complete=false` means the index was still catching up) |
| `POST` | `/api/sessions` | create a session |
| `GET` | `/api/sessions/{id}` | session history |
| `PATCH` | `/api/sessions/{id}` | rename a session (pins the title; an empty title clears it) |
| `POST` | `/api/sessions/{id}/title/refresh` | regenerate the title from the first user message (`?force=1` overrides a user pin) |
| `GET` | `/api/permission-presets` | selectable permission presets (built-in + config overrides) |
| `GET` | `/api/sessions/{id}/permission` | the preset in effect for one session |
| `PUT` | `/api/sessions/{id}/permission` | switch the session's preset (`{preset, confirm}`; `yolo` needs `confirm`) |
| `DELETE` | `/api/sessions/{id}` | delete a session |
| `GET` | `/api/sessions/{id}/traces?limit=10` | persisted turn traces, newest first (404 when the session does not exist) |
| `GET` | `/api/settings` | settings snapshot |
| `PUT` | `/api/settings` | save settings |
| `POST` | `/api/settings/test` | test the provider connection |
| `POST` | `/api/settings/roles` | save a role |
| `DELETE` | `/api/settings/roles/{name}` | delete a role |
| `GET` | `/api/settings/skills/targets` | skill directories an upload can install into |
| `POST` | `/api/settings/skills/upload` | install an uploaded skill package (.zip / .tar.gz) |
| `GET` | `/api/files/roots` | browsable roots (majortom home + workspace) |
| `GET` | `/api/files/list?root=&dir=` | list one directory |
| `GET` | `/api/files/read?root=&path=` | read one file (truncated past 512 KB) |
| `GET` | `/api/files/raw?root=&path=` | raw bytes of one file (images / binary previews) |
| `GET` | `/api/files/diff?root=&path=` | whole-file HEAD vs working-tree content for one path |
| `GET` | `/api/files/changes?root=` | files under one root that differ from HEAD |
| `GET` | `/api/scheduled-tasks` | list scheduled tasks (with the latest run summary) |
| `POST` | `/api/scheduled-tasks` | create a scheduled task |
| `GET` | `/api/scheduled-tasks/{id}` | one scheduled task |
| `PUT` | `/api/scheduled-tasks/{id}` | update a scheduled task (reloads cron) |
| `DELETE` | `/api/scheduled-tasks/{id}` | delete a scheduled task and its run history |
| `POST` | `/api/scheduled-tasks/{id}/run` | trigger one run now |
| `GET` | `/api/scheduled-tasks/{id}/runs` | run history (newest 200 kept) |
| `GET` | `/api/v1/ws?session_id=` | session WebSocket (legacy alias: `/ws`) |

WebSocket messages — the client sends `chat`, `command`, `shell`, `interrupt`, `approval_response`,
`question_response`, `resume`, `agents_list`, `agents_cancel`, `subscribe_trace`, `unsubscribe_trace`;
the server sends `ready`, `event` (`assistant_delta`, `assistant`, `thinking_delta`, `tool_call`,
`tool_result`, `notice`, `plan`, `todo`, `session_title`),
`message`, `approval_request`, `question_request`, `done`, `turn_active`, `turn_started`, `trace`,
`trace_subscribed`. `turn_active` is sent right after `ready` when the session already has a turn
running, carrying the turn id and the assistant text produced so far.

Sessions run in parallel: each session gets its own runtime (conversation history, goal/plan, plan mode,
active role, model/provider override, tool approver), so two sessions can be mid-turn at the same time.
Turns inside one session are still serialized, and `!` shell commands are refused while that session is
busy. A session runtime is kept for a short idle grace period after its last WebSocket closes so
reconnects keep per-session state.

## Tool-chain tracing and the web Inspector

Every turn writes structured spans (turn / llm / tool / tool_exec / approval / policy / storage / mcp)
to `<data_dir>/traces/toolchain.jsonl` (defaults to `~/.majortom/traces/toolchain.jsonl`).

In the web console, the **Inspector** panel shows those spans for the current and recent turns as a call
list with inline waterfall bars: filter by type / failure / slow calls, search tool name, target path and
arguments, click a row for overview / arguments / result, drag the handle to resize, and dock it right or
bottom. Export the current turn as JSON or Markdown. See
[docs/internals/inspector.md](docs/internals/inspector.md) for the full contract.

From the CLI, `majortom trace [--turns N] [--session ID] [--json]` or the interactive `/trace` command
reports wall-clock breakdown, LLM time-to-first-token, tool end-to-end/execution/pre-execution latency
distributions, max concurrency, approval wait time, policy evaluation and storage time. Disable tracing
with `telemetry = "off"` or `MAJORTOM_TELEMETRY=off`.

Measure concurrency end to end against a fake LLM (starts `majortom serve` on an isolated `MAJORTOM_HOME`,
so it never touches `~/.majortom`):

```bash
go build -o bin/majortom ./cmd/server
node scripts/chat-concurrency-test.mjs --sessions 8 --delay 600 --rounds 3 --json /tmp/conc.json
```

It reports the serial baseline, the cross-session speedup, the peak number of in-flight model requests,
whether two chats in one session stay serialized (and are both answered), and that `interrupt` ends a turn
early with a cancel error plus the "Interrupted this turn." notice. The port must be in 58787–58799.

## Repository layout

```
cmd/server/
  main.go            entry point (calls run.Run)
  run/               subcommand dispatch, web server, local REPL, remote TUI client
  handler/           Gin handlers (session REST / WebSocket / commands / subagents / health check)
  middleware/        route middleware (Recovery / RequestID / Logger / NoCache / BodyLimit)
  router/            Gin engine and route registration (API group + frontend static assets)
frontend/            React + Vite + TS web console, build output embedded into the binary
tui/                 terminal TUI (sibling of frontend)
cmd/desktop/         native desktop shell (mygo): main window
internal/
  app/agent/
    agent.go         stable entry point (public aliases)
    core/            runtime host: cortex session/factory wiring, sessions, tool policy, goal plan, model switching
    adapters/        host capability adapters (instructions / skills / store / memory / workspace / hooks / audit)
    policy/          host approval layer (ApprovalPolicy / Bridge / CommandPolicy) on cortex agent/policy
    prompt/          system prompts and per-session appended prompts
    role/            role pack discovery
    tools/           majortom-specific tools (stdio MCP, get_time, ...)
    usage/           token usage and cost accounting
    telemetry/       tool-chain span recording
  appdto/            DTOs shared across domains (GoalState, SubagentInfo, ...)
  config/            config loading and the ~/.majortom home directory
  di/                Google Wire dependency injection (wire.go -> wire_gen.go)
  pkg/util/          shared helpers
  pkg/charmbracelet/ embedded terminal UI dependencies (vendored fork, third-party)
```

The web layer uses Gin directly: `router` registers the routes above and installs middleware; `handler`
only deals with Gin request contexts; `run/server.go` starts `http.Server` and handles graceful shutdown.

## Development

```bash
make build          # go build ./...
make test           # go test -count=1
make race           # same package set with -race
make fmt vet tidy layers sizes lint strict-lint

cd frontend && npm install && npm run build   # produces frontend/dist (embedded via go:embed)
cd frontend && npm run dev                    # dev mode, proxies /api to 127.0.0.1:8787
go run github.com/google/wire/cmd/wire ./internal/di   # regenerate wire_gen.go after changing providers
```

Development workflow, package-layering rules and the required checks (coverage floor, Conventional
Commits) are documented in [CONTRIBUTING.md](CONTRIBUTING.md). Architecture decisions live in
[docs/adr/](docs/adr/README.md); area ownership and the "if you add X you also touch Y" map are in
[docs/dev-map.md](docs/dev-map.md); the coverage baseline is in
[docs/internals/testing.md](docs/internals/testing.md).

## License

[Apache License 2.0](LICENSE). Commercial use, including derivative works, must credit the
project — see [NOTICE](NOTICE).
