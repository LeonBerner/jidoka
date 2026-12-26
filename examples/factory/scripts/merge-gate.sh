#!/bin/sh
# Judge whether the pull request is safe to auto-merge under the merge policy.
# The judge runs without forge tokens, so it cannot push, comment or merge as
# Tsune. It still has the network access its runner gives it, such as to its
# model provider.
# Skips branches with no commits beyond the base branch or unaccepted reviews.
set -e
rm -f "$TSUNE_DIR/merge-gate.json"
base_ref="${TSUNE_BASE_REF:-origin/HEAD}"
ahead=$(git rev-list --count "$base_ref..HEAD")
if [ "$ahead" = 0 ]; then
  exit 0
fi
if [ -f "$TSUNE_DIR/review.json" ] && [ "$(tsune verdict)" != accepted ]; then
  exit 0
fi
env -u TSUNE_FORGE_TOKEN -u GH_TOKEN -u GITHUB_TOKEN -u TSUNE_FORGE_AGENT_TOKEN tsune agent merge-gate
tsune gate --tripwire --base "$base_ref"
