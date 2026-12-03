#!/bin/sh
# Push the branch, then have agents/publish.md open the pull request. A push
# the forge rejects fails the step with the forge's answer, so the job fails and the
# merge step never runs. A branch with no commits beyond the base branch
# needed no change, so nothing is pushed.
set -e
base_ref="${JIDOKA_BASE_REF:-origin/HEAD}"
ahead=$(git rev-list --count "$base_ref..HEAD")
if [ "$ahead" = 0 ]; then
  [ -s "$JIDOKA_DIR/result.md" ] || echo "The work needed no change." > "$JIDOKA_DIR/result.md"
  exit 0
fi
jidoka push
jidoka agent publish
