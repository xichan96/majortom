# 0006. Async background tasks

- Status: Proposed
- Date: 2026-12-29
- Deciders: XiChan

## Context

majortom (mjt) runs a conversation session as one `Runtime` plus a cortex
session; turns of one session are serialized by `turnGate`. Today async
execution is partial and split across three mechanisms:

- **Background shells** — cortex's `Bash` supports `run_in_background: true`
  (and `background: true`) and returns a `shell_id`; `job_output` polls output
  and `job_kill` terminates. There is **no completion notification**: the model
  must poll, and the job is killed when the cortex session closes.
- **Read-only subagents** — `delegate_to_agent` (cortex `agent/subagent`) has
  `spawn` / `wait` / `list` / `cancel`. `spawn` returns a `task_id` immediately
  but the subagent only has read-only tools (Read/Glob/Grep/WebFetch/WebSearch),
  at most 3 concurrent per session, default 3 minute timeout, and no completion
  notification.
- **Scheduled tasks** — `internal/app/agent/scheduler` runs cron-driven `script`
  or `agent.task` jobs in an isolated per-session runtime
  (`NewSessionRuntime`), with timeout and run history; `Engine.RunNow` and
  `POST /api/scheduled-tasks/:id/run` trigger a manual run. It is cron-oriented
  and does not report a result back into the originating conversation.

There is no way to start a full (write-capable) agent task from a conversation,
continue working or end the turn, and receive the result later. This ADR records
the design chosen to fill that gap.

Reference implementations reviewed on this machine:

- **Codex** (`/Volumes/MacAPP/project/ai/codex`): core multi-agent tools
  (`spawn_agent`, `send_input`, `followup_task`, `wait_agent`, `list_agents`,
  `close_agent`, `resume_agent`) with final-status notifications and mailbox
  messaging; unified-exec terminal sessions (`exec_command` + `write_stdin`).
- **pi** (`/Volumes/MacAPP/project/ai/pi`): the default coding-agent has no
  built-in async task framework (synchronous Bash, a synchronous subagent
  *example* extension). `packages/durable` (experimental) provides persistent
  tasks, background anchors, child tasks, task graph and restart recovery;
  `apps/p2/plugins/subagents` uses it for background subagents.

Two kinds of runtime policy must stay separate:

- **Conversational guards** — wait guard, exact-cycle loop guard, progress judge,
  hint streak — apply only to interactive conversation sessions. Unattended
  runs (scheduled `agent.task`, background tasks) set `SetAutomated(true)` and
  skip them.
- **Permission classifier** — an auto-mode safety gate, not a loop guard. It
  stays enabled for automated runs whenever `permission_classifier = true`;
  `SetAutomated(true)` must **not** disable it.

## Decision

Adopt a **lightweight native async task design** in three layers, borrowing
Codex's tool semantics and pi-durable's report-back idea without adopting either
project's full runtime. The following prerequisites must be satisfied before L2
is implemented.

### Prerequisites (P0)

1. **Scheduler ownership / `Runtime.close()`**
   - `Runtime.close()` currently calls `rt.Toolbox.Scheduler.Stop()` even for a
     `borrowed` per-session runtime, and `NewSessionRuntime` copies
     `parent.Toolbox.Scheduler` into the child. Closing any per-session runtime
     (Web slot idle timeout, session deletion, scheduled task completion) must
     never stop the host-owned scheduler engine. Only the non-borrowed host
     runtime stops it.
   - A regression test must assert: closing a child runtime does not call
     `Stop()`; closing the host runtime does once.

2. **Permission model**
   - `permission_profile` is a model-supplied tool argument. It must never
     escalate beyond the caller's effective profile (`EffectivePermissionProfile`):
     a `readonly`/`ask` caller cannot request `auto`/`full`. The task may only
     narrow the profile.
   - Default profile for `background_task` is the caller's effective profile
     (or narrower), not `auto`. `full` is unavailable for background tasks
     unless explicitly enabled by config.
   - `forbidden` policy decisions remain denied in every profile.
   - The non-interactive approver must not be an implicit `allowAll`. For
     `prompt` actions in a background task: fail closed unless a live approver
     is explicitly routed to the originating session; `ask` profile fails
     closed when no human can answer. The permission classifier remains active
     in auto mode (per the separation above).
   - Audit records include both `task_id` and `origin_session_id`; policy
     `rememberIn` uses the task session id and does not leak approvals into the
     origin session.

3. **Session isolation**
   - v1 does **not** accept a `session_id` input for `background_task`. Every
     task gets a fresh one-shot internal session created by the task manager.
     This removes the cross-session read/write backdoor and the two-runtime
     same-session history overwrite (`ensureSession` runs before `turnGate`).
   - Task sessions are hidden from the normal user session list (e.g. an
     internal/hidden marker or `task-*` namespace filtered by list APIs) and are
     cleaned up by retention. The task record keeps an output preview so
     `status` still works after session cleanup.
   - `status` / `list` / `wait` / `cancel` enforce ownership: a caller may only
     access tasks whose `origin_session_id` matches the calling session.
   - `NewSessionRuntime` does not install a `Questioner` or `subagentHub`; the
     task runtime therefore disables `question` and `delegate_to_agent` (or
     returns explicit "not available in background task" errors), and disables
     `background_task` / `schedule_task` to prevent unbounded recursive
     spawning. `scheduler.agent.task` runtimes use the same policy.
   - "Isolated" means runtime and conversation history only: tasks share the
     same workspace directory and git worktree as the caller. This must be
     stated in the tool description and recorded in the task record
     (`workspace`, model, effective permission profile).

4. **Task runtime ownership and lifecycle**
   - A task runtime's parent is the host root runtime / task manager, **not** the
     per-session runtime that started the task: Web session slots close after
     idle TTL and must not kill a running background task.
   - Closing the host runtime cancels running tasks and marks them
     `interrupted` (or `cancelled` on explicit cancel); task runtime close
     releases its factory/background shells/subagents without stopping shared
     services.
   - `Runtime.Close` behavior on tasks is deterministic and tested.

5. **Host notification and persistent inbox**
   - Introduce explicit host abstractions (`TaskNotifier` / `SessionInbox`)
     instead of relying on `Agent.OnEvent` (single slot, active turn only) and
     `Agent.Steer` (active turn only, race-prone, writes user-role log).
   - Delivery order is atomic: try to deliver to an active turn; on failure (or
     when idle/offline) write a persisted inbox entry keyed by the origin
     session id under `Config.DataDir`. Consumption happens on reconnect / next
     `RunTurn` and marks the entry delivered. Crash window: if the process dies
     after injecting an entry but before marking it delivered, the entry may be
     delivered again on restart; entries carry `task_id` and are deduplicated by
     consumers (at-most-once injection + idempotent `task_id` dedup is the
     accepted semantics).
   - Injected content is structured and bounded (task id, status, duration,
     clipped output preview), wrapped in an explicit untrusted-data fence; raw
     assistant output is never injected as a user instruction or written to the
     session log under the `user` role.
   - Terminal states (`done`, `failed`, `cancelled`, `timeout`, `interrupted`)
     all notify; scheduler `agent.task` runs have no origin conversation and
     never write to a conversation inbox.

6. **Persistence and restart**
   - Task records live under `Config.DataDir` (not a hard-coded home path),
     directories `0700`, files `0600`, written via temp file + rename.
     `task_id` is unguessable and path-validated.
   - The host runtime scans the task store at startup: `running` and `queued`
     tasks become `interrupted` (no mid-turn resume). Graceful shutdown marks
     in-flight tasks deterministically before exit.
   - `serve` and local TUI/REPL may share one data dir. Task records carry an
     owner process identity (pid + start time) or a lock file so a second
     process does not mark another live process's running tasks interrupted;
     concurrent writes to the same record/inbox are serialized.
   - Retention limits (count/TTL) bound task records and task sessions.

### L1. Background shell completion notification

When a `Bash` call executes with `run_in_background` / `background` and returns
a `shell_id`:

- obtain the session's `shell.BackgroundShellManager` from the execution
  context (`shell.BackgroundShellManagerFromContext`); take `shell_id` from the
  structured tool result, never by parsing text;
- start a watcher goroutine bound to the shell's lifetime (no leak on kill /
  close);
- on completion emit a host `notice` and an audit entry with shell id, clipped
  command summary and exit status;
- if the parent session has an active turn, attempt delivery via the notifier;
  otherwise enqueue the persisted notification/inbox path above;
- distinguish natural exit from shutdown/kill: closing the cortex session or
  factory kills background shells; watchers must not emit false completion
  notices or attempt to steer a closing session;
- automated runtimes (scheduled/background tasks) do not send host notices to
  an interactive UI; completion stays in the task context;
- note that background shells are owned by the cortex session and die when that
  session/runtime closes; L1 does not make them survive restart.

### L2. `background_task` tool

A new tool `background_task` runs one full agent turn in an isolated
per-session runtime via the shared runner (see L3).

Tool actions:

| action | input | output |
|---|---|---|
| `start` | `instruction` (required), optional `model`, `permission_profile` (narrow only), `timeout_seconds`, `max_steps` | `task_id`, `session_id` (internal, not accepted as input) |
| `status` | `task_id` | task record (status, output preview, error) |
| `list` | optional `status` | task records owned by the caller session |
| `cancel` | `task_id` | cancelled / not running (idempotent) |
| `wait` | `task_id`, optional `wait_timeout_ms` | task record or `timed_out=true` |

Task lifecycle: `queued -> running -> done | failed | cancelled | timeout | interrupted`.

Rules:

- Task state transitions are persisted atomically before/after each transition;
  session flush completes before `done` is recorded so preview and history agree.
- Concurrency: default per-origin limit 3 and a global limit; exceeding the
  limit either rejects immediately or queues with an explicit `queued` state
  (decision: reject by default, queue only when `background_task_queue=true`);
  `cancel` on a queued task marks it cancelled without starting it; `wait` on a
  queued task counts against `wait_timeout_ms`.
- `timeout_seconds` defaults to 300, capped at 3600 (matches scheduler).
  `max_steps` defaults to 100 (or the global `max_steps` when set), bounding
  token spend because conversational guards are skipped.
- `wait` is bounded by `background_task_wait_max_ms` and respects context
  cancellation; it waits on the task record's completion signal, never on the
  task runtime being reachable.
- Task runtime runs with `SetAutomated(true)` (skips wait guard, loop guard,
  progress judge, hint streak) but keeps the permission classifier and the
  deterministic approval policy.
- Report-back uses the notifier/inbox above; `status/list/wait` are always
  available as a pull path.

### L3. Shared isolated-turn runner

Extract the common "run one agent turn in an isolated session runtime" logic
into an exported runner in `core` (scheduler already imports core, so scheduler
becomes a thin adapter; a separate neutral package would create an import cycle
through `NewSessionRuntime`/`Runtime`). `scheduler.runAgentTask` and
`background_task` both use it so timeout, run records, permission profile,
tool policy and session lifecycle cannot drift. This lands with L2 in P1, not
later.

### Out of scope

- Codex-style agent tree, mailbox protocol, fork-history, send-input /
  interrupt / resume of live agent threads.
- pi-durable-style crash recovery of an in-flight turn, durable task graph, or
  ownership-based abort semantics.
- Persistent background shell processes across process restarts.
- Filesystem/worktree isolation, task panel/HTTP API/front-end/TUI management
  UI, multi-task aggregated display, retry policies (P2 candidates; if not
  scheduled they stay explicitly out of scope for v1).

## Consequences

- A conversation can offload a full write-capable task and keep working or end
  the turn without polling; completion is visible to the user and the model
  through a persisted, exactly-once delivery path.
- Background shell jobs stop requiring manual polling.
- Automated tasks skip conversational guards by design but keep the permission
  classifier and approval policy; cost is bounded by `max_steps`, timeout and
  concurrency limits.
- New state: a small task store, a persistent per-session inbox, and process
  ownership/locking. It is not a durable workflow engine; restart marks
  in-flight tasks interrupted.
- Prerequisite fixes: scheduler ownership in `Runtime.close()` and the
  classifier/automated boundary must land before L2.
- Existing `delegate_to_agent` remains the right tool for cheap, read-only
  parallel exploration; `background_task` is for full isolated work.

## Configuration keys

All follow the existing flat TOML style, `MAJORTOM_*` env overrides and
`clampDefaults` validation:

- `background_task_enabled` (default true)
- `background_task_max_concurrent` (per origin, default 3)
- `background_task_max_concurrent_global` (default 10)
- `background_task_default_timeout_seconds` (default 300)
- `background_task_max_timeout_seconds` (default 3600)
- `background_task_max_steps` (default 100)
- `background_task_wait_max_ms` (default 60000, cap e.g. 600000)
- `background_task_allow_full_permission` (default false)
- `background_task_max_output_chars` (record/notice preview cap)
- `background_task_retention_count` / `background_task_retention_days`
- `background_task_queue` (default false: reject at concurrency limit; true queues)
- `background_notify_enabled` (L1, optional)
- `permission_classifier` (existing; stays effective for automated runs unless
  explicitly disabled)

## Alternatives considered

- **Codex-style full multi-agent runtime.** Rejected: requires thread
  fork/resume, mailbox, agent tree, and cross-agent notification protocol; mjt
  has a single-runtime-per-session model and already has read-only delegation.
  Cost outweighs benefit.
- **pi-durable-style persistent task graph.** Rejected: mjt sessions are
  file-backed and have no mid-turn crash recovery; adding durable storage and
  task-graph semantics is a large rewrite for little near-term gain.
- **Only extend `delegate_to_agent`.** Rejected: its read-only restriction is a
  security boundary and the cortex subagent manager is not designed for
  write-capable full turns; conflating them would weaken the boundary.
- **Only use scheduler `agent.task` + `RunNow`.** Rejected: scheduler is
  cron-oriented; there is no conversation-scoped task id, wait/cancel, or
  result report-back, and its store is keyed by scheduled task rather than
  one-shot invocation.
- **Reuse an existing `session_id` for background tasks.** Rejected for v1:
  model-supplied session ids allow cross-conversation read/write and concurrent
  runtimes on one session overwrite history.
- **Skip the permission classifier for automated runs.** Rejected: the
  classifier is an auto-mode safety gate; skipping conversational loop guards
  must not disable it.

## Implementation phases

1. **P0 prerequisites** — fix `Runtime.close()` scheduler ownership and the
   `automated`/classifier boundary; define and implement notifier/inbox
   abstraction, task store, startup scan and ownership locking.
2. **P1** — L1 background shell watcher + notice/audit/delivery; L2
   `background_task` tool and shared L3 runner with scheduler adapter; core
   config keys, retention, audit fields, tool-policy restrictions (no nesting,
   no `question`/`delegate_to_agent`), tests.
3. **P2** — worktree/filesystem isolation, task panel/HTTP API/UI, aggregated
   multi-task display, retry policy, detailed metrics; documentation/dev-map
   sync.

## Testing plan

- **L1**: background Bash completion emits one notice + audit with shell id,
  exit status and clipped command summary; normal Bash unaffected; active-turn
  delivery exactly once and turn-end race falls back to inbox; idle/offline
  notification queued and consumed on reconnect/next turn; closing/killing a
  shell does not emit a false completion; concurrent shells; no watcher leak
  (`-race`); automated runtime behavior; verified ctx manager and structured
  `shell_id` wiring.
- **L2**: `start` returns immediately; every lifecycle transition including
  `timeout`; `queued` semantics, cancel on queued/running (idempotent, race with
  completion/timeout); `wait` timeout/cancel bounds; ownership checks on
  `status/list/wait/cancel`; cross-session access rejected; permission profile
  narrowing only (readonly/ask cannot request auto/full); default profile
  equals caller or narrower; classifier still active in automated tasks;
  approver never blocks (no live connection) and forbidden stays denied;
  `background_task`/`schedule_task`/`question`/`delegate_to_agent` unavailable
  inside task runtimes; concurrency limits; task session hidden and retention
  cleanup; audit includes task_id/origin_session_id; output summary fencing and
  clipping; delivery exactly once across active/idle/offline/restart; scheduler
  tasks never deliver into conversation inbox.
- **Restart/storage**: startup scan marks `running` and `queued` interrupted;
  graceful shutdown; atomic writes under `Config.DataDir`; corrupted record
  tolerance; retention; multi-process owner check does not mis-kill a live
  process's tasks.
- **L3/regression**: closing any `NewSessionRuntime` child does not stop the
  shared scheduler; host close stops it once; scheduler `agent.task` run
  records/timeout/permission behavior unchanged after sharing the runner;
  existing `go test ./...` (with `-race`), layering check and file-size gate
  pass.
