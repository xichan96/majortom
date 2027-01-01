# Repo map, ownership and bus factor

Who to ask, and what breaks when they are away. Keep this table honest: a
missing second reader is written as 「待指定」, never invented. The Go-side
mirror is `.github/CODEOWNERS`.

## Ownership

| Area | Paths | Owner | Second reader |
|---|---|---|---|
| Runtime host | `internal/app/agent/core/`, `internal/app/agent/agent.go` | @xichan96 | 待指定 |
| Approval policy | `internal/app/agent/policy/` | @xichan96 | 待指定 |
| Host adapters | `internal/app/agent/adapters/` | @xichan96 | 待指定 |
| Host management (file browser) | `internal/app/files/` | @xichan96 | 待指定 |
| Skill package install (upload) | `internal/app/skills/` | @xichan96 | 待指定 |
| Telemetry / tracing | `internal/app/agent/telemetry/` | @xichan96 | 待指定 |
| Harness evals | `internal/app/agent/eval/`, `cmd/server/run/eval.go` | @xichan96 | 待指定 |
| Extensions | `internal/app/agent/adapters/extensions/`, `core/extensions.go`, `policy/bridge.go` (grants) | @xichan96 | 待指定 |
| Scheduled tasks | `internal/app/agent/scheduler/` | @xichan96 | 待指定 |
| Background tasks | `internal/app/agent/core/background_*.go`, `isolated_turn.go`, `runtime_inbox.go`, `cmd/server/handler/background_tasks.go`, `tui/commands.go` (`/tasks`), `tui/background_tasks.go` (interactive panel) | @xichan96 | 待指定 |
| Prompt, roles, tools | `internal/app/agent/{prompt,role,tools,usage}/` | @xichan96 | 待指定 |
| HTTP / WS service | `cmd/server/{router,handler,middleware}/`, `cmd/server/run/server.go` | @xichan96 | 待指定 |
| Desktop shell | `cmd/desktop/` | @xichan96 | 待指定 |
| CLI / REPL | `cmd/server/run/{local,remote,run}.go` | @xichan96 | 待指定 |
| Terminal UI | `tui/` | @xichan96 | 待指定 |
| Web console | `frontend/src/` | @xichan96 | 待指定 |
| Config and home layout | `internal/config/`, `internal/appdto/` | @xichan96 | 待指定 |
| Wiring | `internal/di/` | @xichan96 | 待指定 |
| Build, CI, gates | `.github/`, `scripts/`, `Makefile` | @xichan96 | 待指定 |
| Vendored fan-out | `internal/pkg/charmbracelet/` | upstream (do not fork further) | — |

`internal/pkg/charmbracelet` is a vendored fork with no tests; treat it as
third-party code. Fixes belong upstream, and local patches need a comment saying
why the fork exists.

Trimmed from upstream, so a re-vendor must keep them out again: `bubbles/spinner`
and `bubbles/textinput` (no callers anywhere), `glamour/styles/*.json` (themes are
Go variables; the generator was never vendored, so the `go:generate` line went
too), and per-module repo cruft
(`.golangci.yml`, `.goreleaser.yml`, `.editorconfig`, `.gitattributes`, `.gitignore`,
`Taskfile*`, `README.md`, `CONTRIBUTING.md`, `examples.sh`, `gallery.sh`).

### Review rules

- A change to an area with a named second reader needs a review from that reader
  or the owner — self-approval does not count.
- Areas with 「待指定」 still need a review from someone other than the author;
  the reviewer also becomes the better candidate for the second-reader slot.
- Adding a new package or a new gate requires updating this table in the same
  PR.

## Where changes usually land

| If you add… | You also have to touch |
|---|---|
| an HTTP route | `cmd/server/router/router.go`, the handler in `cmd/server/handler/`, `README.md` route list, and a test in `cmd/server/router/router_test.go` |
| a session search field or ranking rule | `internal/appdto/session_search.go` (field names + hit DTO), `internal/app/agent/adapters/store/search_index.go` (`searchDocFromSession`, `searchFieldWeight`, `searchSnippet`, `SearchOptions`), `internal/app/agent/adapters/store/search_fold.go` (text folding + term extraction), `internal/app/agent/adapters/store/search_worker.go` (debounced background reconciliation + `hasPendingLocked`), `frontend/src/types.ts` + `components/SessionItem.tsx` (snippet highlight), and the route `GET /api/sessions/search` |
| a TUI session search panel change | `tui/search_panel.go` (panel state + render), `tui/search_resume.go` (resuming a hit), `tui/remote_search.go` (remote client transport), the `/search` dispatch in `tui/commands.go` and `tui/remote.go`, and the key routing in `tui/keybinding.go` / `tui/remote.go` |
| a desktop-only capability (tray, menu, updater) | `cmd/desktop/main.go` and an ADR under `docs/adr/` when it changes the release/packaging story |
| a file-browser capability | the package `internal/app/files/` (`Manager` for the API surface, `List`/`Read`/`Roots`/`Raw`/`Diff` underneath), the DTO in `internal/appdto/files.go`, and the shared UI component `frontend/src/components/files/FileBrowser.tsx` (preview dispatch lives in `frontend/src/components/files/FilePreview.tsx` + `frontend/src/files/preview.ts`, with the YAML/TOML parser in `frontend/src/files/previewStructured.ts` and the syntax highlighter in `frontend/src/files/previewCode.ts`; the diff view is `frontend/src/components/files/FileDiffView.tsx` + `frontend/src/files/diff.ts`) |
| a scheduled-task field or task type | `internal/app/agent/scheduler/{types,runner,registry}.go` (the `Task`/`Run` JSON contract), `frontend/src/scheduler/types.ts` (same contract on the TS side), the panel `frontend/src/scheduler/ScheduledTasksPanel.tsx`, and the routes in `cmd/server/router/router.go` |
| a scheduled-task host change (engine lifecycle, `schedule_task` injection) | `internal/app/agent/scheduler/attach.go` (the `Attach` hook), `internal/app/agent/core/runtime.go` (`Options.SchedulerHook`, `Close` → `Stop`), `internal/di/provider.go`, and ADR 0005 |
| a WS message type | `cmd/server/handler/agent_ws.go`, `frontend/src/types.ts`, the handler in `frontend/src/App.tsx`, and `tui/remote.go` (the remote TUI ignores frames it does not know, so a web-console-only frame such as `turn_active` is fine to leave out there); the frame list in `README.md` |
| an agent event kind (e.g. `thinking_delta`, `todo`) | `internal/app/agent/core/types.go` + `agent_events.go` (emit side; `todo` is emitted from `telemetry_wire.go` via `todo_events.go`), `tui/model.go` + `tui/render.go` (in-process TUI), `tui/remote.go` (remote TUI), `frontend/src/App.tsx` + `types.ts` (web console), `README.md` WS event list |
| an extension surface | `adapters/extensions/` (discovery/host/registry), `core/extensions.go` (tool policy + `/extensions` summary), `cmd/server/handler/agent_commands.go` + `tui/commands.go` + `cmd/server/run/local.go` + `frontend/src/components/Composer.tsx`, and `docs/internals/extensions.md` |
| an eval scenario | a JSON file under `internal/app/agent/eval/scenarios/`, `docs/internals/evals.md`; keep `docs/adr/0007-eval-harness.md` constraints (whitelisted config, workspace-relative paths) |
| a trace / Inspector message (`trace`, `turn_started`, `trace_subscribed`) | `frontend/src/inspector/types.ts`, `frontend/src/inspector/useInspector.ts`, the handler in `frontend/src/App.tsx`, and the contract in `docs/internals/inspector.md` §4.3 |
| the `event` payload (`tool_call` args, …) | `internal/app/agent/core/types.go` (`Event`), `cmd/server/handler/agent_ws.go`, `frontend/src/types.ts`, `tui/remote.go` |
| a config key | `internal/config/config*.go` (preset keys live in `permission_presets.go`), the sample in `majortom init` (`cmd/server/run/local.go` usage text), `README.md` |
| a per-session persisted field (goal / todos / workspace / permission preset / title) | `internal/app/agent/adapters/store/types.go` (`SessionData`) + a `SaveSession*` setter in `store/sessions.go` with its `cachedSaveSession*` twin in `store/session_cache.go` (and a copy in `cloneSessionData`), the core writer in `internal/app/agent/core/`, the `ready` snapshot in `cmd/server/handler/agent_ws.go`, and the client restore (`tui/remote.go`, `frontend/src/App.tsx` + `types.ts`) |
| a settings-modal field | `internal/appdto/settings.go` (`SettingsPayload` + `SettingsUpdate`), `internal/app/agent/core/settings.go` (snapshot) + `settings_update.go` (validation/merge), `frontend/src/types.ts`, `frontend/src/components/settings/SettingsModal.tsx` (`editablePatch`), and the section in `frontend/src/components/settings/sections.tsx` (+ control in `controls.tsx`, `tomlPreview`) |
| a permission preset field or preset rule | `internal/config/permission_presets.go`, `internal/appdto/permission.go`, `internal/app/agent/core/permission_presets.go`, and the modal table `frontend/src/components/settings/controls.tsx` (`PermissionPresetsTable`) |
| a project-level config file | its loader in `internal/config/` (`.mjt/` files), the trust gate in `internal/app/agent/core/` (`mcpServerConfigs`), `README.md` |
| an agent tool | the tool package under `internal/app/agent/tools/` or cortex, the approval rules in `internal/app/agent/policy/`, and a test with a fake provider |
| a slash command | `tui/input.go` (suggestions), `cmd/server/handler/agent_commands.go` (map + help), `frontend/src/components/Composer.tsx` (menu), the usage text in `cmd/server/run/local.go`, and — when it changes runtime state — `tui/commands.go` (in-process TUI) and `cmd/server/run/local.go` (plain REPL) |
| first-run / LLM onboarding | `cmd/server/run/local.go` (`firstRunNotice`, no-model guard), `internal/app/agent/core/runtime.go` (`rebuildFactory` tolerates an empty model), `tui/setup.go` (`/setup` wizard, auto-opens when no model), web console Settings modal (`/api/settings`) |
| a lifecycle hook event | `internal/app/agent/adapters/hooks/hooks.go`, the call sites in `core/`, and the hook docs in `README.md` |
| a gate or lint rule | `.github/workflows/ci.yml`, `Makefile`, `CONTRIBUTING.md`, and an ADR under `docs/adr/` |

## Bus factor

Every area above has one owner and no named second reader. The concrete risks:

- A PR that only the owner can review blocks on the owner's availability.
- Gate changes are self-reviewed because the same person wrote the gate.

The mitigation that costs nothing: name a second reader for one area per month,
starting with the area that changed most in the last quarter.
