# majortom

A standalone, local-first agent: role packs + skills, tool-call approval policies,
local/network/MCP tools, read-only subagents, message queueing, automatic context
compaction, and a classic inline TUI / web console.
The agent runtime is built directly on top of cortex's session/factory pipeline, laid out as:

```
internal/app/agent/
  agent.go            stable entry point (public aliases)
  core/               runtime host: cortex session/factory wiring, sessions, tool policy, goal plan, model switching
  adapters/           majortom host capability adapters (instructions / skills / store / memory / workspace / hooks / audit)
  policy/             approval policy engine + cortex approval pipeline Bridge / CommandPolicy
  prompt/             system prompts and per-session appended prompts
  role/               role pack (Role Pack) discovery
  tools/              majortom-specific tools (stdio MCP, get_time, etc.)
  usage/              token usage and cost accounting
```

## Quick start

```bash
go build -o bin/majortom ./cmd/majortom
./bin/majortom init          # generate a sample config at ~/.majortom/config.toml
./bin/majortom               # interactive TUI
./bin/majortom "check disk usage"
```

Development workflow, package-layering rules and the required checks (`make fmt
vet test layers lint`, coverage floor, Conventional Commits) are documented in
[CONTRIBUTING.md](CONTRIBUTING.md). Architecture decisions live in
[docs/adr/](docs/adr/README.md); area ownership and the "if you add X you also
touch Y" map are in [docs/dev-map.md](docs/dev-map.md); the coverage
baseline is in [docs/internals/testing.md](docs/internals/testing.md).

## Home directory `~/.majortom`

Created automatically on first run (override with `MAJORTOM_HOME`):

```
~/.majortom/
├── config.toml       configuration (model, provider, api_key, approval mode, ...)
├── AGENTS.md         global rules (rules/*.md is also supported)
├── skills/           user skills (one <name>/SKILL.md per skill)
├── agents/           custom roles (<name>.md or <name>/role.md)
├── rules/            extra global rules (*.md)
├── hooks/            lifecycle hook scripts
├── sessions/         session logs and history
├── hosts/            host profiles
├── runbooks/         operational runbooks
├── incidents/        incident records
└── corrections/      correction records
```

Project-level rules live in `.mjt/AGENTS.md` (or a root `AGENTS.md`) or `.majortom/rules/*.md` at the project root.

Generic built-in tools (provided by cortex): `Bash`, `Read`/`Write`/`Edit`/`Glob`/`Grep`,
`WebSearch`/`WebFetch`, `skill`, `todo`, `question`, `job_output`/`job_kill`;
majortom adds: `memory` (local experience/preferences), `update_plan` (goals and plans), `get_time`,
`delegate_to_agent` (read-only subagent), and `mcp__*` (stdio MCP servers).

MCP servers come from `[[mcp_servers]]` in `~/.majortom/config.toml` plus the project-level
`.mjt/.mcp.json` (`{"mcpServers": {"<name>": {"type": "stdio", "command": "...", "args": [...]}}}`).
The project file spawns a repository-controlled command, so it only loads when the project is trusted
(`/trust on`); a `config.toml` server with the same name wins.

## Role packs

Role directories: `~/.majortom/agents/<role>/role.md` (or a single-file `<name>.md`), `~/.majortom/roles`,
`./.majortom/agents`, `./.claude/agents`, `~/.claude/agents`. Directory-based roles may ship their own `skills/` directory.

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
Skills can also be placed in `~/.majortom/skills`, `~/.claude/skills`, `./.claude/skills`, `./.majortom/skills`, `$MAJORTOM_SKILLS`.

Running `/init` in the interactive UI makes the agent analyze the current repository and generate/update the
project rules file `.mjt/AGENTS.md` (root `AGENTS.md` is still read when present). Project rules are loaded only after `/trust on`; `/rules` shows what was loaded.

## Working directory

The agent starts in the process working directory (the directory you launched it from), which is what the
`Bash` tool runs in and what relative `Read` / `Write` / `Edit` / `Glob` / `Grep` paths resolve against.

Switch it without restarting:

- Web console: click the directory chip (📁) on the left of the composer bar, type a path or pick the parent /
  a recently used directory.
- TUI / web / plain REPL: `/cd <dir>` (no argument shows the current directory; `/cwd` is an alias).

A relative path resolves against the current directory and `~` expands to your home directory; the directory must
already exist. Switching refreshes everything that depends on the directory — project rules (`/rules`), project
skills and roles, the workspace permission override, hooks — and MCP servers are reconnected on the next launch.
The choice is stored on the session (`workspace` in `sessions/<id>.json`), so reconnecting or resuming that
session restores the same directory; a directory that no longer exists falls back to the launch directory.

## Repository layout

```
cmd/majortom/
  main.go            entry point (calls run.Run)
  run/
    run.go           subcommand dispatch (serve / local / tui / init / config / notes)
    server.go        starts the Gin HTTP / WebSocket service (graceful shutdown)
    local.go         local CLI / plain-text REPL
    remote.go        remote TUI client
  handler/           Gin handlers (session REST / WebSocket / commands / subagents / health check)
  middleware/        route middleware (Recovery / RequestID / Logger / NoCache / BodyLimit)
  router/            Gin engine and route registration (API group + frontend static assets)
frontend/            React + Vite + TS web agent, build output embedded into the binary
tui/                 terminal TUI (sibling of frontend)
internal/
  app/agent/         agent (core / adapters / policy / prompt / role / tools / usage)
  appdto/            DTOs shared across domains (GoalState, SubagentInfo, ...)
  config/            config loading and the ~/.majortom home directory
  di/                Google Wire dependency injection (wire.go -> wire_gen.go)
  pkg/util/          shared helpers
  pkg/charmbracelet/ embedded terminal UI dependencies
```

The web layer uses Gin directly: `router` registers `/api/sessions`, `/api/settings`, `/api/v1/ws` (plus the legacy `/ws`) and
installs middleware; `handler` only deals with Gin request contexts; `run/server.go` starts `http.Server`
and handles graceful shutdown.

Frontend development and build:

```bash
cd frontend && npm install && npm run build   # produces frontend/dist (embedded via go:embed)
cd frontend && npm run dev                    # dev mode, proxies /api to 127.0.0.1:8787
go run github.com/google/wire/cmd/wire ./internal/di   # regenerate wire_gen.go after changing providers
```

## Web service architecture (sessions shared with the web UI)

```bash
./bin/majortom serve --listen :8787     # start the web service (HTTP + WebSocket, web console at /)
./bin/majortom tui --server http://127.0.0.1:8787  # TUI client connected to the web service (latest session by default, or --session)
# local mode is still available: ./bin/majortom local [original CLI/args]
```

The server owns the agent runtime, sessions, roles/skills, approval policy, memory, and tools; both the web UI and
the TUI are WebSocket clients: `/api/v1/ws?session_id=` sends `chat` / `command` / `approval_response` /
`question_response` / `subscribe_trace` / `unsubscribe_trace` and receives `ready` / `event` (assistant_delta,
assistant, tool_result, notice) / `message` / `approval_request` / `question_request` / `done` / `trace_subscribed` /
`turn_started` / `trace`; HTTP exposes `/api/sessions`, `/api/sessions/{id}`
(GET history / PATCH rename / DELETE), `/api/sessions/{id}/traces?limit=10` (GET the persisted turn trace of one
session, newest turns first; 404 when the session does not exist), `/api/settings` (GET snapshot / PUT save), `/api/settings/test`,
`/api/settings/roles` (POST) and
`/api/settings/roles/{name}` (DELETE), `/healthz`.
Once a session is open in the web UI, a TUI attached to the same `--session` sees the same context and streamed output.

Sessions run in parallel: each session gets its own runtime (conversation history, goal/plan, plan mode, active
role, model/provider override, tool approver), so two sessions can be mid-turn at the same time. Turns inside one
session are still serialized, and `!` shell commands are refused while that session is busy. A session runtime is
kept for a short idle grace period after its last WebSocket closes so reconnects keep per-session state.

Measure it end to end against a fake LLM (starts `majortom serve` on an isolated `MAJORTOM_HOME`, so it never
touches `~/.majortom`):

```bash
go build -o bin/majortom ./cmd/majortom
node scripts/chat-concurrency-test.mjs --sessions 8 --delay 600 --rounds 3 --json /tmp/conc.json
```

It reports the serial baseline, the cross-session speedup, the peak number of in-flight model requests, whether
two chats in one session stay serialized (and are both answered), and that `interrupt` ends a turn early with a
cancel error plus the "Interrupted this turn." notice. The port must be in 58787–58799.

## Tool-chain tracing and performance analysis

Every turn writes structured spans (turn / llm / tool / tool_exec / approval / policy / storage / mcp)
to `<data_dir>/traces/toolchain.jsonl` (defaults to `~/.majortom/traces/toolchain.jsonl`).
Use `majortom trace [--turns N] [--session ID] [--json]` or the interactive `/trace` command to inspect
wall-clock breakdown, LLM time-to-first-token, tool end-to-end/execution/pre-execution latency distributions,
max concurrency, approval wait time, policy evaluation and storage time. Disable with `telemetry = "off"` or
`MAJORTOM_TELEMETRY=off`.
