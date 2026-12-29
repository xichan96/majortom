# 0007. Harness eval scenarios and execution boundary

- Status: Proposed
- Date: 2026-12-29
- Deciders: XiChan

## Context

Unit tests cover individual guards (loop guard, dedup, wait guard, progress
judge, classifier breaker) with in-package fakes, but they do not measure how
the assembled `core.Runtime` behaves end to end, and there is no shared way to
run regression scenarios or compare results across changes. Reference
implementations (Codex, Pi) ship eval infrastructure; Pi's `packages/evals`
inspired the report/baseline/trust split.

majortom has no OS sandbox by design and keeps its agent engine in the external
cortex repository. Any eval runner must therefore not assume filesystem or
process isolation, and must not require changing cortex.

## Decision

1. Add `internal/app/agent/eval`: a declarative JSON scenario runner that drives
   the real `core.Runtime` with a scripted OpenAI-compatible SSE server
   (routed by fake model names for main/judge/classifier) for deterministic runs,
   and optionally the configured provider for `live_only` scenarios.
2. Expose a structured turn outcome (`Agent.LastTurnResult()` returning
   `TurnOutcome` values) from core so evals and UIs do not depend on error
   text. Guards record their outcome directly; cortex stop causes map onto the
   same enum.
3. Scenario files are executable input. Scenario `config` is a whitelist
   (no hooks, MCP servers, API keys or `permission_profile`); workspace paths
   must be relative and cannot escape the temp workspace; external scenario
   directories are trusted sources only. Live runs clear user hooks/MCP config
   and use temp data dirs.
4. Runner isolation: temp workspace/data dir; `HOME`/`MAJORTOM_HOME` pointed at a
   temp dir and all `MAJORTOM_*` variables cleared for the duration of a run
   (process-global; not parallel-safe).
5. Reports are JSON schema 1 with summary and per-scenario metrics; `--baseline`
   compares compatible reports (same schema/version/mode) and fails on
   regressions. Deterministic metrics are reported as deltas but do not gate via
   exit code.
6. `majortom eval` CLI runs the suite; `make eval` and CI run the deterministic
   suite; live evals remain manual/opt-in and are never run in the default CI.

## Consequences

- Guard thresholds and prompt changes gain end-to-end regression coverage
  without an API key.
- Core gains a small structured outcome API that hosts can also use.
- Eval scenarios cannot inject hooks yet (deliberate, for the trust boundary);
  hook/extension scenarios come with the extension system work.
- The runner mutates process environment while executing; tests must not call
  `eval.Run` in parallel with other env-mutating tests.
