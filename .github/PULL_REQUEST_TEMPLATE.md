## Summary

<!-- What changes, and why? Link the issue. -->

## Type

- [ ] fix
- [ ] feat
- [ ] refactor
- [ ] test
- [ ] docs / CI
- [ ] breaking change (migration note required)

## Verification

- [ ] `gofmt -l` clean (`make fmt`)
- [ ] `go build ./...` / `go vet ./...`
- [ ] `make test` (or `go test -race ./...`)
- [ ] coverage floor (≥44%) and `make layers` / `make sizes` boundary gates
- [ ] focused tests added/updated for the changed behaviour
- [ ] if `frontend/` changed: `npm run typecheck && npm run lint && npm test`, then `npm run build` and commit `frontend/dist`
- [ ] if a new route / WS message / config key / gate was added: `docs/dev-map.md` table updated
- [ ] if a rule others must follow changed: ADR added under `docs/adr/`

## Local instance safety

- [ ] manual testing used an isolated `MAJORTOM_HOME` and a port in 58787–58799
- [ ] no scratch/debug files left in the diff

## API / compatibility

<!-- New exports, changed signatures, deprecations, migration notes. -->

## Risk

<!-- Shutdown/concurrency/security implications; rollback plan. -->
