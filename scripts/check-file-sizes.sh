#!/usr/bin/env bash
# check-file-sizes.sh enforces the file-size ratchet described in CONTRIBUTING.md.
#
# Every tracked production Go file outside the vendored charmbracelet fork must
# stay at or below $LIMIT lines. Files that were already over the limit when the
# gate was introduced are frozen in scripts/file-size-baseline.txt with their
# size at freeze time as a ceiling: they may shrink, never grow. Do not
# regenerate the baseline to accept a new violation — split the file instead.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

LIMIT=800
BASELINE=scripts/file-size-baseline.txt

tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT

# "<lines> <path>" for every tracked production Go file.
git ls-files '*.go' \
	| grep -v '^internal/pkg/charmbracelet/' \
	| grep -v '_test\.go$' \
	| while IFS= read -r f; do
		printf '%s %s\n' "$(wc -l <"$f" | tr -d ' ')" "$f"
	done >"$tmp"

awk -v limit="$LIMIT" -v baseline="$BASELINE" '
  NR == FNR {
    if ($0 ~ /^#/ || NF < 2) next
    ceiling[$2] = $1
    listed[$2] = 1
    next
  }
  {
    lines = $1; path = $2
    if (path in ceiling) {
      if (lines > ceiling[path]) {
        printf "::error::%s grew to %d lines (ceiling %d); split it instead of raising the ceiling\n", path, lines, ceiling[path]
        fail = 1
      } else if (lines < ceiling[path]) {
        printf "note: %s is down to %d lines (ceiling %d); lower the baseline to keep the ratchet tight\n", path, lines, ceiling[path]
      }
      seen[path] = 1
    } else if (lines > limit) {
      printf "::error::%s has %d lines (limit %d); split it before landing\n", path, lines, limit
      fail = 1
    }
  }
  END {
    for (p in listed) if (!(p in seen)) printf "note: baseline entry %s no longer matches a tracked file; remove it from %s\n", p, baseline
    if (fail) exit 1
    print "file sizes OK"
  }
' "$BASELINE" "$tmp"