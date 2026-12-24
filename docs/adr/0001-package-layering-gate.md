# 1. Package layering gate

- Status: Accepted
- Date: 2026-12-24
- Deciders: @xichan96

## Context

majortom is a host on top of cortex, not a fork of it. The host capabilities
(instructions, skills, store, memory, workspace, hooks, audit) are adapters that
the runtime host (`internal/app/agent/core`) calls through aliases in
`internal/app/agent`; the entry points (`cmd`, `tui`, `frontend`) sit on top.
Without an enforced edge the adapters drift into calling core directly and the
entry points start sharing helpers, which makes the host impossible to test in
isolation and impossible to re-wire with a different cortex version.

## Decision

`scripts/check-layers.sh` runs `go list -deps` over the package patterns and
fails when an import points upwards:

```
internal/pkg       (L1) leaf helpers, no other majortom package
internal/config    (L2) ~/.majortom layout; no internal/app
internal/appdto    (L2) shared DTOs; no internal/app
internal/app/agent/adapters (L3) host capabilities; no internal/app/agent/core
internal/app       (L4) runtime host; no cmd, tui or frontend
internal/di        (L5) wire providers; no cmd or tui
cmd, tui, frontend (L6) entry points; tui does not import cmd
```

The gate runs in CI on every push and PR. Shared code moves down a layer; the
layer definitions in CONTRIBUTING.md are the source of truth for the prose.

## Consequences

- The runtime host can be built and tested without `cmd` or `tui`.
- Adapters cannot take a shortcut through `core`; a capability that needs
  runtime state takes it as a parameter or via an alias in `internal/app/agent`.
- `internal/di` stays the only place that knows the full wiring graph.
- Out of scope: the vendored `internal/pkg/charmbracelet` fork, which is L1 by
  convention and excluded from the checks.

## Alternatives considered

- **No gate, review only.** The edges held for a few months and then
  `tui` started importing `cmd` helpers; prose alone does not scale.
- **One module per layer (Go internal packages already do this).** Go only
  enforces `internal/` visibility, not direction between siblings.
