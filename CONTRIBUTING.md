# Contributing to majortom

Thanks for helping build a local-first agent. majortom is a thin host on top of
cortex's session/factory pipeline; the project optimizes for a small, readable
tree with hard boundaries between layers.

## Prerequisites

- Go **1.26+** (see `go.mod`; CI pins `go-version`).
- Node **24+** and npm (only if you touch `frontend/`).
- `golangci-lint` **v2.15.0** (see `.golangci.yml`).

## Setup

```bash
git clone https://github.com/xichan96/majortom.git
cd majortom
go build -o bin/majortom ./cmd/majortom
```

`frontend/dist` is committed and embedded into the binary via `go:embed`; the
web console builds without a Node toolchain, but rebuilding it requires npm.

## Required checks

Run these before opening a pull request (most are wrapped by `make`):

```bash
gofmt -l .                       # must print nothing (make fmt)
go build ./...                   # make build
go vet ./...                     # make vet
go test -race ./... -count=1 -timeout=10m   # make race
make layers                      # scripts/check-layers.sh
make sizes                       # scripts/check-file-sizes.sh
golangci-lint run --timeout=5m   # make lint
go mod tidy -diff                # make tidy
cd frontend && npm run typecheck && npm run lint && npm test   # if frontend/ changed
```

CI additionally runs:

- **Strict lint** (`.golangci.strict.yml`) on *changed lines only* against
  `origin/main`: `errcheck`, `bodyclose`, `gosec`, `gocritic`, `revive` doc
  rules, and complexity gates (`gocyclo <= 15`, `funlen <= 80`, `gocognit <= 20`).
  The complexity gates are waived for `*_test.go`.
- **Coverage gate**: total ≥ **44%**, measured over `./...` minus the vendored
  `internal/pkg/charmbracelet` fork (which has no tests).
- **File-size gate**: production Go files ≤ **800** lines, with a
  shrink-only baseline for files that were already over; see
  [ADR 0002](docs/adr/0002-file-size-ratchet.md).
- **Frontend checks**: `npm ci && npm run typecheck && npm run lint && npm test
  && npm run build`, then it fails if `frontend/dist` differs from what was
  committed. `npm audit --omit=dev` runs in the nightly workflow: advisories are
  published against unchanged code, so they must not redden unrelated PRs.
- **Platform build**: `go build ./...` on Ubuntu, macOS and Windows; the test
  suite also runs on macOS.
- **govulncheck** against the reachable code.
- **Commit messages**: Conventional Commits subject, ASCII/English only.

Actions in `.github/workflows/` are pinned to commit SHAs with the release tag
in a trailing comment — Dependabot needs that comment to propose upgrades.
Never change a pin to a moving tag.

## Running a local instance without touching real data

`serve` binds `:8787` and reads/serves `~/.majortom` by default, so a manual
test can write into a real session log or a real config. Always isolate:

```bash
export MAJORTOM_HOME="$(mktemp -d)"                # throwaway home, never ~/.majortom
./bin/majortom serve --listen 127.0.0.1:58787      # dedicated test port range
```

- Test servers bind `127.0.0.1` and use ports **58787–58799**; never bind
  `8787`, and never point manual tests at an instance someone else is using.
- Set `MAJORTOM_HOME` (or `--data-dir`) for every manual run: without it the
  process creates sessions, notes and trace files under `~/.majortom`.
- `VITE_API_PROXY=http://127.0.0.1:58787 npm run dev` in `frontend/` points the
  dev server at your isolated instance instead of the default `8787`.
- Tests must not depend on either: unit tests use `t.TempDir()` and `httptest`.
  If a test needs a temp home, set `MAJORTOM_HOME` with `t.Setenv`.
- Clean up: kill the test server and remove the temp home; leaving a listener on
  a test port is what makes the next person's test fail.


## Package layering

`make layers` (`scripts/check-layers.sh`) enforces these edges with
`go list -deps`:

```
internal/pkg       (L1) leaf helpers — imports no other majortom package
internal/config    (L2) ~/.majortom layout and config loading; must not import internal/app
internal/appdto    (L2) shared DTOs; must not import internal/app
internal/app/agent/adapters (L3) host capabilities (instructions/skills/store/memory/workspace/hooks/audit)
                              must not import internal/app/agent/core
internal/app       (L4) runtime host; must not import cmd, tui or frontend
internal/di        (L5) wire providers (wire.go -> wire_gen.go); must not import cmd or tui
cmd, tui, frontend (L6) entry points; tui must not import cmd
```

Do not add a dependency that points one layer upwards; if you need shared code,
move it down a layer.

## Tests

- Every behaviour change needs a focused test; concurrency changes must pass
  `-race`.
- Prefer table-driven tests and fakes over sleeps or live services. Unit tests
  must not require network access or an LLM API key; use `httptest`, `t.TempDir`
  and fake providers.
- Add a benchmark when you change a hot path.
- New Go tests go in a sibling `*_test.go` file, not inline in production code.
- Frontend tests live next to the source as `*.test.ts` and run under `vitest`
  with no DOM: pure logic (markdown, api helpers, tool formatting) is the
  target. Components can be smoke-tested with `renderToString` from
  `react-dom/server` in a `.test.tsx` file (no DOM needed); interactive tests do
  need a DOM environment and are not set up yet.
- If a test is flaky, say so in the PR, don't memoize a sleep around it. Fix the
  race or quarantine it with an issue link — a known-flaky test that nobody
  tracks is worse than a failing one.
- Temporary debug files (scratch tests, repro scripts) must not be committed;
  turn the repro into a real test or delete it before the PR.

## Comments and commits

- Commit subjects follow **Conventional Commits** and must be **English**:
  `<type>(<scope>): <summary>` (e.g. `fix(tui): keep picker selection in range`).
- Discussion and code comments may be Chinese; do **not** mass-translate
  existing comments — translation churn hides real changes in review.
- Public API reachable from an entry point should carry godoc.
- Do not add `Co-Authored-By` or other AI-attribution trailers. The commit author
  is the person who owns the change.

## Docs and decisions

- Architecture decisions that change a rule others must follow get an ADR under
  [`docs/adr/`](docs/adr/README.md) — copy `0000-template.md`, add a row to the
  index, and never rewrite an accepted ADR (supersede it instead).
- Ownership per area, review rules, and the "if you add X you also touch Y"
  table live in [`docs/dev-map.md`](docs/dev-map.md). Update the table in
  the same PR when you add a route, message type, config key or gate.
- The file-size baseline (`scripts/file-size-baseline.txt`) only shrinks:
  delete an entry when the file drops below 800 lines, never add one.
