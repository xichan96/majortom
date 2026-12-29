GO ?= go
NPM ?= npm

# internal/pkg/charmbracelet is a vendored fork with no tests; keep it out of
# the coverage math so the percentage reflects majortom's own code.
PKGS = $(shell $(GO) list ./... | grep -v '/internal/pkg/charmbracelet')

.PHONY: all build fmt vet tidy test race cover layers sizes lint strict-lint frontend eval clean

all: fmt vet build test

build: frontend
	$(GO) build ./...

fmt:
	gofmt -w .

vet:
	$(GO) vet ./...

# Fails when go.mod / go.sum are not tidy.
tidy:
	$(GO) mod tidy
	$(GO) mod tidy -diff

test:
	$(GO) test $(PKGS) -count=1 -timeout=10m

race:
	$(GO) test -race $(PKGS) -count=1 -timeout=10m

# Coverage floor: CI requires >= 44% (see CONTRIBUTING.md). Raise the gate as
# coverage improves; the floor exists to stop regressions.
cover:
	$(GO) test -race -covermode=atomic -coverprofile=coverage.out -count=1 -timeout=10m $(PKGS)
	@$(GO) tool cover -func=coverage.out | tail -1

# Enforce the package layering documented in CONTRIBUTING.md.
layers:
	./scripts/check-layers.sh

# File-size ratchet: 800-line limit, shrink-only baseline (docs/adr/0002).
sizes:
	./scripts/check-file-sizes.sh

lint:
	golangci-lint run --timeout=5m

# Strict linters on changed lines only (needs origin/main).
strict-lint:
	golangci-lint run --config=.golangci.strict.yml --new-from-rev=origin/main --timeout=5m

# Rebuild the embedded web console (frontend/dist is committed).
frontend:
	cd frontend && $(NPM) ci && $(NPM) run build

# Deterministic harness evals (scripted fake model, temp HOME, no API key).
eval:
	$(GO) run ./cmd/server eval

clean:
	rm -f coverage.out
	$(GO) clean -testcache
