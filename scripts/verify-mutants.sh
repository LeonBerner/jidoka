#!/usr/bin/env bash
# Runs each formal check, then shows that it fails on a deliberately broken
# version of what it checks. A mutant is a patch in
# .jidoka/verify/<check>/mutants/*.patch whose header, before the diff, has two
# lines:
#
#   Breaks: what the patch breaks, in the code's own terms.
#   Expect: text the check's output must contain when it fails.
#
# The script checks out the tracked files as they are now into a temporary
# worktree. There it runs each check's command from its SKILL.md, which must
# pass. Then it applies each mutant in turn, runs the command again and resets
# the worktree. A mutant is caught when the command fails and prints the expected
# text, so a patch that only breaks the build proves nothing. Name checks to run
# only theirs.

set -euo pipefail

root=$(git rev-parse --show-toplevel)
cd "$root"

checks=("$@")
if [[ ${#checks[@]} -eq 0 ]]; then
  for skill in .jidoka/verify/*/SKILL.md; do
    [[ -f "$skill" ]] && checks+=("$(basename "$(dirname "$skill")")")
  done
fi

# The tracked files as they are in the working tree, staged or not.
snapshot=$(git stash create)
snapshot=${snapshot:-HEAD}

work=$(mktemp -d)
cleanup() {
  git worktree remove --force "$work/tree" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT
git worktree add --quiet --detach "$work/tree" "$snapshot"

# run runs a check's command in the worktree, with its output in $work/out.
run() {
  (cd "$work/tree" && bash -c "$1") >"$work/out" 2>&1
}

failed=0
for check in "${checks[@]}"; do
  skill=.jidoka/verify/$check/SKILL.md
  command=$(awk 'NR == 1 && $0 != "---" { exit } NR > 1 && $0 == "---" { exit } sub(/^command: */, "")' "$skill")
  if [[ -z "$command" ]]; then
    echo "$skill names no command" >&2
    failed=1
    continue
  fi
  patches=(".jidoka/verify/$check/mutants/"*.patch)
  if [[ ! -f "${patches[0]}" ]]; then
    echo "$check has no mutants in .jidoka/verify/$check/mutants" >&2
    failed=1
    continue
  fi
  if ! run "$command"; then
    echo "CHECK FAILS  $check: $command fails on the code as it is" >&2
    tail -n 40 "$work/out" >&2
    failed=1
    continue
  fi
  echo "passes  $check"
  for patch in "${patches[@]}"; do
    expect=$(sed -n 's/^Expect: *//p' "$patch" | head -n 1)
    if [[ -z "$expect" ]]; then
      echo "$patch has no Expect: line" >&2
      failed=1
      continue
    fi
    if ! git -C "$work/tree" apply "$root/$patch"; then
      echo "MUTANT DOES NOT APPLY  $patch: the code it breaks has changed, so update the patch" >&2
      failed=1
    elif run "$command"; then
      echo "MUTANT SURVIVED  $patch: $command passed on the broken code" >&2
      failed=1
    elif ! grep -qF -- "$expect" "$work/out"; then
      echo "MUTANT FAILED FOR ANOTHER REASON  $patch: the output does not contain \"$expect\"" >&2
      tail -n 40 "$work/out" >&2
      failed=1
    else
      echo "caught  $patch"
    fi
    git -C "$work/tree" reset --quiet --hard "$snapshot"
    git -C "$work/tree" clean --quiet -fdx
  done
done
exit "$failed"
