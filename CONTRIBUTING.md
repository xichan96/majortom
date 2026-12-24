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
golangci-lint run --timeout=5m   # make lint
go mod tidy -diff                # make tidy
```

CI additionally runs:

- **Strict lint** (`.golangci.strict.yml`) on *changed lines only* against
  `origin/main`: `errcheck`, `bodyclose`, `gosec`, `gocritic`, `revive` doc
  rules, and complexity gates (`gocyclo <= 15`, `funlen <= 80`, `gocognit <= 20`).
  The complexity gates are waived for `*_test.go`.
- **Coverage gate**: total ≥ **44%**, measured over `./...` minus the vendored
  `internal/pkg/charmbracelet` fork (which has no tests).
- **Frontend build**: `npm ci && npm run typecheck && npm run build`, then it
  fails if `frontend/dist` differs from what was committed.
- **Platform build**: `go build ./...` on Ubuntu, macOS and Windows; the test
  suite also runs on macOS.
- **govulncheck** against the reachable code.
- **Commit messages**: Conventional Commits subject, ASCII/English only.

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

## Comments and commits

- Commit subjects follow **Conventional Commits** and must be **English**:
  `<type>(<scope>): <summary>` (e.g. `fix(tui): keep picker selection in range`).
- Discussion and code comments may be Chinese; do **not** mass-translate
  existing comments — translation churn hides real changes in review.
- Public API reachable from an entry point should carry godoc.
