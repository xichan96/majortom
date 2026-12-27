# 3. Desktop shell on mygo

- Status: Proposed
- Date: 2026-12-25
- Deciders: @xichan96

## Context

`cmd/desktop` ships a native window around the existing local runtime. It adds
one dependency — `github.com/egoist/mygo` — and that dependency forces the
module's `go` directive from `1.26.0` to `1.27.3`, which is a repo-wide change:
CI, the nightly workflow and `CONTRIBUTING.md` all pin the toolchain.

mygo is at `v1.0.0-beta.16`. Its API is not frozen, and it is a pure-Go
desktop framework (no cgo), so `go build ./...` keeps working on every platform
the CI matrix covers.

The desktop shell needs no new protocol. The frontend already uses relative
URLs (`fetch('/api/sessions')`) and derives its WebSocket URL from
`location.host`, and `router.New` already embeds `frontend/dist`. A window that
loads `http://127.0.0.1:<port>` is therefore the whole integration.

## Decision

1. `cmd/desktop` is the only place that imports mygo. No package under
   `internal/` or `tui/` may import it, so swapping the shell later is a change
   to one file.
2. The desktop shell serves the same Gin engine as `majortom serve`, bound to
   `127.0.0.1` on a kernel-assigned port (`:0`). It never binds `0.0.0.0`, never
   reuses 8787, and shuts the server down on quit. There is no inbound exposure
   and no auth layer, because only the local process can connect.
3. The frontend is not modified for the desktop shell. If a future feature needs
   a native capability (tray, menu, updater), it is added behind the existing
   HTTP/WS contract or as a mygo binding in `cmd/desktop` only.
4. Packaging, signing, notarization and auto-update stay out of scope until the
   shell is used by more than a developer build; they get their own ADR.
5. The `go` directive moves to `1.27.3` and the toolchain pins move with it.
   Downgrading mygo below the version that requires 1.27.3 is not a supported
   path.

## Consequences

- `go build ./...` now requires Go 1.27.3+ for every contributor, including
  people who never touch `cmd/desktop`.
- mygo is a beta dependency: a minor upgrade may need a migration pass in
  `cmd/desktop/main.go`. The blast radius is one file by decision 1.
- The desktop binary is another `main` package in the module, so the CI
  platform matrix and `go vet ./...` cover it for free.
- Out of scope: Windows/Linux window behaviour beyond compiling, app bundling,
  and the `majortom serve` deployment story.

## Alternatives considered

- **Wails v3.** Stable, but pulls in cgo and a Node-based build step, which
  breaks the `CGO_ENABLED=0` cross-compile the rest of the repo relies on.
- **Electron/Tauri sidecar.** Ships a second runtime and a second toolchain for
  a window that only needs to render one SPA.
- **No desktop shell.** `majortom serve` plus a browser tab already works, but
  it needs a terminal and a manual port; the shell removes both.
