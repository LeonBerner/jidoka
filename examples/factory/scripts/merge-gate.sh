#!/bin/sh
# Judge whether the pull request is safe to auto-merge under the merge policy.
# The judge runs without forge tokens, so it cannot push, comment or merge as
# Jidoka. It still has the network access its runner gives it, such as to its
# model provider.
# Skips branches with no commits beyond the base branch or unaccepted reviews.
set -e
rm -f "$JIDOKA_DIR/merge-gate.json"
base_ref="${JIDOKA_BASE_REF:-origin/HEAD}"
ahead=$(git rev-list --count "$base_ref..HEAD")
if [ "$ahead" = 0 ]; then
  exit 0
fi
if [ -f "$JIDOKA_DIR/review.json" ] && [ "$(jidoka verdict)" != accepted ]; then
  exit 0
fi
env -u JIDOKA_FORGE_TOKEN -u GH_TOKEN -u GITHUB_TOKEN -u JIDOKA_FORGE_AGENT_TOKEN jidoka agent merge-gate
jidoka gate --tripwire --base "$base_ref"
