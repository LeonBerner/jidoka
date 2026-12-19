#!/bin/sh
# Push the branch, have agents/publish.md write the pull request's title and
# body, then open it. The agent gets a token that only reads, so this script,
# not the agent, opens the pull request. A push the forge rejects fails the
# step with the forge's answer, so the job fails and the merge step never runs.
# A branch with no commits beyond the base branch needed no change, so nothing
# is pushed.
set -e
base_ref="${JIDOKA_BASE_REF:-origin/HEAD}"
ahead=$(git rev-list --count "$base_ref..HEAD")
if [ "$ahead" = 0 ]; then
  [ -s "$JIDOKA_DIR/result.md" ] || echo "The work needed no change." > "$JIDOKA_DIR/result.md"
  exit 0
fi
jidoka push
rm -f "$JIDOKA_DIR/pr-title.txt" "$JIDOKA_DIR/pr-body.md"
jidoka agent publish
for file in pr-title.txt pr-body.md; do
  if [ ! -s "$JIDOKA_DIR/$file" ]; then
    echo "publish: the agent wrote no $file" >&2
    exit 1
  fi
done
url=$(jidoka pr open --title "$(head -n 1 "$JIDOKA_DIR/pr-title.txt")" --body-file "$JIDOKA_DIR/pr-body.md")
echo "Opened: $url" > "$JIDOKA_DIR/result.md"
