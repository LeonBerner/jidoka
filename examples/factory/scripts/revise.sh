#!/bin/sh
# Fix what the review found, then review the change again. The agent that made
# the fixes does not judge them: the fresh review's verdict is the one that
# counts. When the review asked for nothing, no agent runs.
set -e
[ "$(tsune verdict)" = revision_needed ] || exit 0
tsune agent revise
mv "$TSUNE_DIR/review.json" "$TSUNE_DIR/first-review.json"
tsune agent review
tsune verdict
