# Testing

Baselines measured on 2026-12-24 with `make cover` (Linux/macOS, `go 1.27`,
`-race -covermode=atomic` over `./...` minus `internal/pkg/charmbracelet`).

## Go coverage baseline

Total: **45.3%** (CI floor **44%** — a regression gate, not a target).

| Package | Coverage | Note |
|---|---|---|
| `cmd/server/middleware` | 77.1% | |
| `cmd/server/router` | 74.4% | end-to-end REST + WS with a fake LLM |
| `cmd/server/run` | 8.9% | flag parsing only; the TUI paths are not unit-tested |
| `internal/app/agent/adapters/audit` | 79.8% | |
| `internal/app/agent/adapters/hooks` | 70.8% | |
| `internal/app/agent/adapters/memory` | 37.2% | |
| `internal/app/agent/adapters/store` | 55.4% | |
| `internal/app/agent/core` | 55.7% | the big one; target 70% |
| `internal/app/agent/policy` | 61.6% | |
| `internal/app/agent/prompt` | 5.3% | prompt text only; low value |
| `internal/app/agent/telemetry` | 82.6% | |
| `internal/pkg/toolfmt` | 67.1% | |
| `tui` | 48.1% | model/update covered, rendering paths are not |

Packages with **no tests** (0.0%): `cmd/server`, `cmd/server/handler`,
`internal/app/agent/adapters/{instructions,skills,workspace}`,
`internal/app/agent/{role,tools,usage}`, `internal/appdto`,
`internal/config`, `internal/di`, `internal/pkg/util`, `tui/styles`.

These are honest zeros, not oversights in this document: `handler` is exercised
through `router_test.go` (Go's coverage is per-package, so the coverage lands in
`router`, not in `handler`), and `role`/`usage`/`config` are small wrappers that
need only a table-driven test to move off zero.

## Rules

- **The coverage floor is a regression gate.** Raise it when the tree improves;
  never lower it to merge a PR.
- PRs that touch `internal/app/agent/core` or `tui` state the before/after
  package percentage in the PR body. Numbers, not adjectives.
- No network or LLM API key in unit tests: `httptest` for HTTP, a `httptest`
  SSE stub for the model, `t.TempDir()` for files, `t.Setenv("MAJORTOM_HOME", …)`
  for anything that reads the home directory.
- A test that needs `-race` to fail is not a test. Nightly runs `-count=20` on
  the concurrency-sensitive packages (`tui`, `core`, `policy`, `store`) to catch
  ordering and cleanup bugs a single run hides.

## Harness evals

`make eval` (also run in CI) executes the deterministic scenarios in
`internal/app/agent/eval/scenarios/` against the real runtime with a scripted
fake model. See `docs/internals/evals.md` for the scenario schema, isolation
rules and baseline comparison. `go test ./internal/app/agent/eval/` runs the
same suite plus validation/report tests.

## Frontend

`npm test` runs `vitest run`; most files run with no DOM environment, the
interactive ones opt into `happy-dom` with a `// @vitest-environment happy-dom`
pragma at the top of the file.

| File | Tests | Covers |
|---|---|---|
| `src/markdown.test.ts` | 9 | escaping, inline markup, code fences, tables, CRLF |
| `src/api.test.ts` | 18 | field-casing normalisation, 404 as empty history, URL escaping, `fetchSessionTraces` contract |
| `src/history.test.ts` | 10 | `Input: {...}` envelope parsing, tool call flattening + replay order, `turn_id` → `ToolItem.turnId` |
| `src/skillPrompt.test.ts` | 5 | expanding a `/skill` turn back into `/name task` for display |
| `src/toolFormat.test.ts` | 13 | per-tool arg summaries, result size / line counts, truncation |
| `src/toolGroups.test.ts` | 12 | grouping adjacent tool items, step counts, duration, elapsed clock, step labels |
| `src/components/composer.test.ts` | 3 | slash-command popup filtering and insertion |
| `src/components/agent-render.test.tsx` | 12 | `renderToString` smoke: tool group collapsed / live / failed / solo |
| `src/inspector/model.test.ts` | 51 | span → row, `tool_exec` + approval + policy phase split, LLM TTFT, live provisional vs trace end, out-of-order `turn_started`, `(turn_id, call_id)` join, stats / filters / slow-excludes-LLM, `mergeTraceMessage` seq gaps + epoch, `mergeHistoryTrace` |
| `src/inspector/breakpoints.test.ts` | 11 | `layoutMode` / `overlayMode` / `bottomDetailMode` / `sheetMode` / resizer gating + shared class names |
| `src/inspector/prefs.test.ts` | 12 | `clampInspectorSize` bounds, prefs parse/serialise tolerance, reset / size helpers |
| `src/inspector/format.test.ts` | 8 | ms / offset / percentage / timeline-tick formatting |
| `src/inspector/export.test.ts` | 6 | current-turn JSON/Markdown export, table escaping / code fences, safe filenames |
| `src/inspector/InspectorPanel.layout.test.tsx` | 3 | happy-dom: bottom dock detail column is a right-side grid child (wide/medium), right dock keeps stacked layout |
| `src/inspector/InspectorList.virtual.test.tsx` | 4 | windowed list range + SSR row count for large/small lists |
| `src/inspector/inspector-render.test.tsx` | 16 | `renderToString` smoke: panel title / stats / filters / rows, notices (truncated, legacy, capture off), empty + error states, detail tabs, unlinked hints |
| `src/inspector/InspectorResizer.test.tsx` | 17 | happy-dom: separator aria values, keyboard 16px + persistence, dblclick reset, pointer drag (CSS var during drag, commit on up, clamp), `ResizeObserver` breakpoints, sidebar-collapse re-clamp |
| `src/inspector/useInspector.test.tsx` | 14 | happy-dom: `trace_subscribed` snapshot + forced refresh, `turn_started` after spans, seq-gap debounced refresh, `done` waiting for summary / timeout fallback, socket-close settlement, idempotent reconnect merge, tool index |

`happy-dom` is a devDependency. The interactive tests mock what it lacks:
`ResizeObserver`, `matchMedia`, pointer capture (`setPointerCapture`), and a
memory `localStorage` fallback for Node 24 (where the global `localStorage` is
disabled). `App.tsx`, `Composer.tsx` and `ToolGroup.tsx` still have no DOM
tests beyond the `renderToString` smoke; keep logic worth testing out of the
components — `markdown.ts`, `api.ts` and `src/inspector/model.ts` are the model
for that.

## Lint

`npm run lint` runs ESLint (flat config, `frontend/eslint.config.js`) with the
typescript-eslint recommended set plus the two classic react-hooks rules
(`rules-of-hooks`, `exhaustive-deps`). The React-Compiler rules shipped in
`eslint-plugin-react-hooks` 7 (`refs`, `set-state-in-effect`, …) are **off**:
they flag the deliberate "latest closure ref" pattern in `App.tsx` and two
state-sync effects. Turning them on is a refactor, not a config flip — the
five findings they produce today are the work list.
