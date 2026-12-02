#!/bin/sh
# Fix what the review found, then review the change again. The agent that made
# the fixes does not judge them: the fresh review's verdict is the one that
# counts. When the review asked for nothing, no agent runs.
set -e
[ "$(jidoka verdict)" = revision_needed ] || exit 0
jidoka agent revise
mv "$JIDOKA_DIR/review.json" "$JIDOKA_DIR/first-review.json"
jidoka agent review
jidoka verdict
