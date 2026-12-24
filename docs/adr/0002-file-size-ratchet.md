# 2. File-size ratchet

- Status: Accepted
- Date: 2026-12-24
- Deciders: @xichan96

## Context

Six production Go files outside the vendored fork are over 700 lines, and four
are over the 800-line limit the gate enforces:

```
1803 tui/model.go
1182 tui/render.go
1011 tui/remote.go
 930 internal/app/agent/telemetry/telemetry.go
 763 cmd/majortom/run/local.go
 704 internal/app/agent/core/agent.go
```

A file that large stops being reviewable in one pass and turns every unrelated
change into a merge conflict. The usual response — "enforce 800 lines" — cannot
land as-is, because six files would fail on day one and the gate would be turned
off again within a week.

## Decision

`scripts/check-file-sizes.sh` enforces two rules for tracked, non-test Go files
outside `internal/pkg/charmbracelet`:

1. Any file over **800 lines** fails — unless it is listed in
   `scripts/file-size-baseline.txt`.
2. A baseline entry is a **ceiling**, not a waiver: the file may shrink, never
   grow. Lowering the number is always allowed; raising it or adding a new entry
   to accept a violation is not — split the file instead.

When a file drops below 800 lines, its baseline entry is deleted in the same
commit. `_test.go` files are exempt: table-driven tests are legitimately long.

## Consequences

- New code cannot create an oversized file; the four frozen files cannot grow.
- The baseline only shrinks, so the limit converges on the real 800-line rule
  without a flag day.
- Splitting a file is now a reviewable, mechanical change; the ceiling makes it
  visible when a split is forgotten.
- Out of scope: line counts for frontend TypeScript, which has no gate yet.

## Alternatives considered

- **Enforce 800 lines directly.** Six files fail immediately; the gate would be
  disabled by the second PR.
- **Warn only.** Warnings in CI get ignored; the tree grew to 1803 lines with
  no gate at all.
- **A separate `golangci-lint` `funlen` limit.** `funlen` measures functions,
  not files, and the existing tree has functions over 80 lines that are not
  worth splitting.
