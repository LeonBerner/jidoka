#!/bin/sh
# Clone the job's repository into the workspace and switch to the job's branch.
# A job that is run again after a lost runner goes on from what it pushed. A
# merge gate run switches to $JIDOKA_HEAD_SHA, the pull request's head that the
# runs before it left. So it judges that commit and no later one.
set -e
delay="${JIDOKA_CLONE_RETRY_DELAY:-2}"
attempt=1
while true; do
  status=0
  jidoka checkout || status=$?
  if [ "$status" -eq 0 ]; then
    break
  fi
  if [ "$attempt" -ge 3 ]; then
    exit "$status"
  fi
  echo "checkout: clone failed (attempt $attempt of 3); retrying in ${delay}s" >&2
  sleep "$delay"
  find . -maxdepth 1 ! -name . -exec rm -rf -- {} +
  attempt=$((attempt + 1))
  delay=$((delay * 2))
done
# An eval job's clone ends at its base commit, $JIDOKA_BASE_SHA, with its base
# branch there, so it fetches nothing that came later.
if [ -n "${JIDOKA_BASE_BRANCH:-}" ] && [ -z "${JIDOKA_BASE_SHA:-}" ]; then
  if ! git fetch --quiet origin "+refs/heads/$JIDOKA_BASE_BRANCH:refs/remotes/origin/$JIDOKA_BASE_BRANCH"; then
    echo "checkout: target base branch '$JIDOKA_BASE_BRANCH' does not exist on origin" >&2
    exit 1
  fi
fi
if [ -n "${JIDOKA_HEAD_SHA:-}" ]; then
  git cat-file -e "$JIDOKA_HEAD_SHA^{commit}" 2> /dev/null || git fetch --quiet origin "$JIDOKA_HEAD_SHA"
  git switch -c "$JIDOKA_BRANCH" "$JIDOKA_HEAD_SHA"
  exit 0
fi
if git switch "$JIDOKA_BRANCH" 2> /dev/null; then
  exit 0
fi
if [ -n "${JIDOKA_BASE_SHA:-}" ]; then
  # An eval job starts from the commit the job it replays started from.
  git switch -c "$JIDOKA_BRANCH" "$JIDOKA_BASE_SHA"
elif [ -n "${JIDOKA_START_SHA:-}" ]; then
  # A forked job starts from the commit the job it was forked from started from.
  git cat-file -e "$JIDOKA_START_SHA^{commit}" 2> /dev/null || git fetch --quiet origin "$JIDOKA_START_SHA"
  git switch -c "$JIDOKA_BRANCH" "$JIDOKA_START_SHA"
elif [ -n "${JIDOKA_BASE_BRANCH:-}" ]; then
  git switch --no-track -c "$JIDOKA_BRANCH" "origin/$JIDOKA_BASE_BRANCH"
else
  git switch -c "$JIDOKA_BRANCH"
fi
