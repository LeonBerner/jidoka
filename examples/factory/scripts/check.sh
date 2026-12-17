#!/bin/sh
# Run the checks the repository declares in .jidoka/checks.yaml. When one
# fails, one agent gets its output and one round to fix it, and the second run
# decides. A branch with no commits beyond the base branch pushes nothing, so
# it has nothing to check.
set -e
base_ref="${JIDOKA_BASE_REF:-origin/HEAD}"
[ "$(git rev-list --count "$base_ref..HEAD")" != 0 ] || exit 0
status=0
jidoka check || status=$?
[ "$status" != 0 ] || exit 0
# Without checks.json no check ran, such as when checks.yaml does not parse, and
# an agent has nothing to fix.
[ -f "$JIDOKA_DIR/checks.json" ] || exit "$status"
jidoka agent fix-checks
# Only commits are pushed, so a fix left uncommitted would pass here and fail
# in CI.
if ! git diff --quiet HEAD; then
  echo "check: files still have uncommitted changes after fix-checks" >&2
  exit 1
fi
jidoka check
