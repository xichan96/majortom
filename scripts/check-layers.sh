#!/usr/bin/env bash
# check-layers.sh enforces the package layering described in CONTRIBUTING.md.
#
# The checks are pure `go list -deps` greps, so they need no build cache and
# fail fast on an import that points the wrong way.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

MOD="github.com/xichan96/majortom"
fail=0

# check <description> <package-pattern…> -- <forbidden-import-regex>
check() {
	local desc="$1"
	shift
	local pkgs=()
	while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do
		pkgs+=("$1")
		shift
	done
	shift # drop --
	local forbidden="$1"
	local hits
	hits="$(go list -deps "${pkgs[@]}" | grep -E "$forbidden" || true)"
	if [ -n "$hits" ]; then
		echo "::error::$desc"
		echo "$hits" | sed 's/^/  /'
		fail=1
	fi
}

# L1: internal/pkg holds leaf helpers and must not import any other package of
# this module.
check "internal/pkg (L1) must not import other majortom packages" \
	./internal/pkg/... -- "^${MOD}/(cmd|tui|frontend|internal/(app|appdto|config|di))"

# L2: config and shared DTOs sit below the agent layer.
check "internal/config and internal/appdto (L2) must not import internal/app" \
	./internal/config/... ./internal/appdto/... -- "^${MOD}/internal/app/"

# L3: adapters provide host capabilities and must not depend on the runtime host.
check "internal/app/agent/adapters (L3) must not import internal/app/agent/core" \
	./internal/app/agent/adapters/... -- "^${MOD}/internal/app/agent/core"

# L4: the application layer must not know about the entry points.
check "internal/app (L4) must not import cmd, tui or frontend" \
	./internal/app/... -- "^${MOD}/(cmd|tui|frontend)"

# L6: the TUI is a sibling of the CLI, not its dependency.
check "tui must not import cmd" \
	./tui/... -- "^${MOD}/cmd"

# The Go package in frontend/ only embeds dist/; it must not reach into the app.
check "frontend must not import cmd, tui or internal" \
	./frontend/... -- "^${MOD}/(cmd|tui|internal)/"

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "layer boundaries OK"
