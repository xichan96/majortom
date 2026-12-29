# Harness evals

`majortom eval` runs declarative agent-harness scenarios against the real
`core.Runtime`. The goal is regression coverage for behaviour that unit tests
with fakes cannot fully exercise end to end: loop guard, tool dedup, wait guard,
progress judge, permission classifier breaker, max steps, and a normal
multi-step task that must not be falsely stopped.

Code: `internal/app/agent/eval`; CLI: `cmd/server/run/eval.go`; built-in
scenarios: `internal/app/agent/eval/scenarios/*.json`.

## Modes

- **Scripted (default, CI)**: a local `httptest` OpenAI-compatible SSE server
  serves scripted responses; no API key, no network. The main model, loop judge
  and permission classifier are configured with distinct fake model names
  (`eval-main`, `eval-judge`, `eval-classifier`) and routed by request `model`,
  never by prompt text.
- **Live (`--live`)**: runs `live_only` scenarios against the provider/model in
  the majortom config (or `--provider/--base-url/--model` overrides). Live runs
  still use a temp workspace and data dir, clear `hooks`/`mcp_servers` from the
  copied config, and turn telemetry off.

Scripted scenarios have a 30s timeout per scenario; live scenarios 5m
(`--timeout` overrides).

## Commands

```bash
majortom eval                                   # deterministic built-in suite
majortom eval --name loop-guard                 # filter by name substring
majortom eval --tag guard --json
majortom eval --report eval-report.json
majortom eval --baseline prev.json --report new.json
majortom eval --dir ./my-scenarios              # add external scenarios (trusted input)
majortom eval --live --model gpt-...            # live scenarios only run when live_only
make eval
```

Exit code is 0 when every run scenario passes and the baseline has no
regression, non-zero otherwise. Reports are written atomically.

## Scenario JSON

```json
{
  "name": "loop-guard-alternating-bash",
  "description": "...",
  "tags": ["guard", "loop-guard"],
  "prompt": "loop forever",
  "workspace": { "files": { "note.txt": "hello\n" } },
  "config": { "approval_mode": "auto", "loop_judge": false },
  "steps": [
    { "tool": "Bash", "args": { "command": "echo a" } },
    { "content": "recovered" }
  ],
  "fallback": { "content": "should not get here" },
  "judge": [{ "content": "{\"verdict\":\"continue\",\"reason\":\"ok\"}" }],
  "classifier": [{ "content": "{\"verdict\":\"allow\",\"reason\":\"routine\"}" }],
  "expect": {
    "outcome": "loop_guard_stop",
    "error_contains": "repeated tool-call cycle",
    "notices_contain": ["Loop guard"],
    "tool_calls_min": 6
  }
}
```

- `steps`: scripted main-model responses (`content` or `tool` + `args`; a step
  with `status >= 400` returns an HTTP error to exercise failure paths).
  `${WORKSPACE}` in `args` expands to the temp workspace. When the queue is
  exhausted the `fallback` is used; without a fallback the fake server returns
  HTTP 500 so unexpected calls fail the scenario instead of passing silently.
- `judge` / `classifier`: scripted replies for the progress judge and permission
  classifier. They are only consumed when those components call their model.
- `config`: whitelist only — `approval_mode` (`manual`|`auto`), `max_steps`,
  `memory_window`, `compress_threshold`, `auto_compact`, `loop_judge`,
  `loop_guard_repeats`, `loop_guard_period`, `permission_classifier`,
  `permission_classifier_on_error` (`deny`|`ask`),
  `permission_classifier_deny_streak`, `permission_classifier_deny_window`,
  `context_window`, `max_tokens`. Unknown fields (hooks, MCP servers, API keys,
  `permission_profile`) are rejected at load time.
- `expect` (at least one assertion required):
  - `outcome`: `completed`, `loop_guard_stop`, `progress_judge_stop`,
    `classifier_stop`, `max_steps_stop`, `context_stop`, `cancelled`, `error`
    (from `Agent.LastTurnResult()`, not error text).
  - `error_contains` / `error_not_contains`
  - `final_contains` / `final_not_contains`
  - `tool_calls_min` / `tool_calls_max`, `main_model_calls_min`,
    `judge_calls_min`, `classifier_calls_min`
  - `tool_names_contains`
  - `tool_results_contain` / `tool_results_not_contain`
  - `notices_contain` / `notices_not_contain`
  - `workspace_files`: `path -> {contains|equals|absent}` (relative paths only)
- `live_only: true` scenarios need `prompt` and have no `steps`; they are
  skipped in scripted runs and counted in `summary.skipped`.

Built-in suite (deterministic): alternating Bash loop guard, hint-streak stop,
wait guard foreground sleep block, bounded `until` allowed, background sleep
allowed, Read/Glob dedup, progress judge warn-then-stop, classifier deny
breaker, classifier error fail-closed breaker, normal Read→Edit→Bash task, max
steps stop. One live smoke scenario (`live-reply-pong`) is skipped by default.

## Isolation

Each run/run-scenario uses a temp workspace and data dir. The runner sets
`HOME`/`MAJORTOM_HOME` to a temp directory and clears all `MAJORTOM_*`
environment variables for the duration of the run, restoring them afterwards, so
user config, approval rules, skills, roles and trust state do not leak into
scenarios. Validity of this is process-global: do not run evals in parallel with
other env-mutating tests in the same process.

## Security boundary

There is no OS sandbox (by design). Scenario files are **executable input**:
a scenario can run Bash tool calls in its temp workspace, so only run suites
from trusted sources. Guards: scenario `config` is whitelisted, workspace paths
must stay relative without `..`, `${WORKSPACE}` can only expand to the temp
workspace, external scenarios cannot shadow built-in names, and `--dir` should
be treated like running a script. Live runs clear user hooks/MCP config and
never print secrets beyond what the configured provider returns.

## Reports and baselines

JSON report schema 1 records `mode`, `model`, `summary` (total/passed/failed/
skipped/pass_rate/duration/by_tag) and per-scenario `result` with `outcome`,
`passed`, `failures`, `metrics` (`duration_ms`, `main_model_calls`,
`judge_calls`, `classifier_calls`, `tool_calls`, `notice_count`, `steer_count`,
`assistant_chars`).

`--baseline FILE` rejects a schema/version/mode mismatch, lists regressions
(pass→fail), fixed cases, added/removed scenarios and deterministic metric
deltas (`tool_calls`, `main_model_calls`, `judge_calls`, `classifier_calls`).
Metric deltas are informational; only failures and regressions affect the exit
code.

## Extending

Add a JSON file under `internal/app/agent/eval/scenarios/` (or a trusted
directory passed via `--dir`) and run `make eval`. Keep scenarios deterministic:
disable `loop_judge`/`permission_classifier` unless the scenario is testing
them, use distinct commands to avoid dedup/loop-guard interference, and assert
structured outcomes plus one or two concrete observable effects.
