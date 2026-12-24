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
- [ ] coverage floor (≥44%) and `make layers` boundary gate
- [ ] focused tests added/updated for the changed behaviour
- [ ] if `frontend/` changed: `npm run build` and commit `frontend/dist`

## API / compatibility

<!-- New exports, changed signatures, deprecations, migration notes. -->

## Risk

<!-- Shutdown/concurrency/security implications; rollback plan. -->
