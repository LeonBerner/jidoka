#!/bin/sh
# Have agents/lessons-write.md make the changes the lessons pass plans, when it
# plans any, then commit what changed under factory/ and push the branch.
# jidoka lessons plan writes lessons-plan.md only when a lesson qualifies.
set -e
[ -s "$JIDOKA_DIR/lessons-plan.md" ] || exit 0
jidoka agent lessons-write
git add -A factory
if ! git diff --cached --quiet; then
  git commit --quiet -m "Propose lessons from people's corrections"
fi
base_ref="${JIDOKA_BASE_REF:-origin/HEAD}"
if [ "$(git rev-list --count "$base_ref..HEAD")" = 0 ]; then
  echo "lessons-write: the agent changed nothing under factory/" >&2
  exit 1
fi
jidoka push
