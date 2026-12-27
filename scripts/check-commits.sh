#!/usr/bin/env bash
# check-commits.sh validates commit messages in a range (PR-only gate).
#
# Rules (see CONTRIBUTING.md):
#   * Conventional Commits subject: <type>[(scope)][!]: <summary>
#   * ASCII/English only — commit messages are English even when the
#     discussion and code comments are Chinese.
#   * No AI-attribution trailers: the commit author owns the change.
#
# Usage: scripts/check-commits.sh <base>..<head>
set -euo pipefail

range="${1:?usage: check-commits.sh <base>..<head>}"

subject_re='^(feat|fix|chore|docs|refactor|test|build|ci|perf|style|revert)(\([a-z0-9._/-]+\))?!?: .+'
trailer_re='^[Cc]o-[Aa]uthored-[Bb]y:|^[Gg]enerated-[Bb]y:'

fail=0
while IFS= read -r sha; do
	[ -z "$sha" ] && continue
	subject="$(git log -1 --format=%s "$sha")"
	if ! printf '%s' "$subject" | grep -Eq "$subject_re"; then
		echo "::error::commit $sha: subject is not a Conventional Commit: $subject"
		fail=1
	fi
	if printf '%s' "$subject" | LC_ALL=C grep -q '[^ -~]'; then
		echo "::error::commit $sha: subject must be ASCII/English: $subject"
		fail=1
	fi
	if bad="$(git log -1 --format=%b "$sha" | grep -E "$trailer_re" || true)" && [ -n "$bad" ]; then
		echo "::error::commit $sha: AI-attribution trailers are not allowed: $bad"
		fail=1
	fi
done < <(git rev-list --no-merges "$range")

if [ "$fail" -ne 0 ]; then
	echo
	echo "Example: feat(tui): add session picker filter"
	exit 1
fi
echo "commit messages OK"
