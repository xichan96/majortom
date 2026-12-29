# Architecture Decision Records

Short, numbered records of the decisions that shape this repository. An ADR
explains *why* a rule exists, so a future reader can tell a deliberate
constraint from an accident.

## When to write one

Write an ADR before you change something other people must follow:

- a new hard gate (CI script, lint rule, coverage floor, file-size limit);
- a package-layering or ownership boundary;
- a wire/contract format shared by two runtimes (Go ↔ TypeScript);
- a decision that reverses an earlier one.

Skip it for bug fixes, refactors that stay inside one package, and anything a
reader can derive from the code in under a minute.

## Process

1. Copy `0000-template.md` to `NNNN-short-slug.md` with the next free number.
2. Set status `Proposed`, open the PR that implements it.
3. On merge, set status `Accepted` and add the row to the index below.
4. Superseding a decision: do **not** rewrite the old file. Set its status to
   `Superseded by NNNN` and link both ways.

## Index

| # | Title | Status |
|---|---|---|
| 0001 | [Package layering gate](0001-package-layering-gate.md) | Accepted |
| 0002 | [File-size ratchet](0002-file-size-ratchet.md) | Accepted |
| 0003 | [Desktop shell on mygo](0003-desktop-shell-mygo.md) | Proposed |
| 0004 | [Scheduled tasks](0004-scheduled-tasks.md) | Accepted |
| 0005 | [Scheduler host wiring](0005-scheduler-host-wiring.md) | Accepted |
| 0006 | [Async background tasks](0006-async-tasks.md) | Proposed |
| 0007 | [Harness eval scenarios and execution boundary](0007-eval-harness.md) | Proposed |
| 0008 | [Extensions reuse the cortex plugin host](0008-extensions.md) | Proposed |
