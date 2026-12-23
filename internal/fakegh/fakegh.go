// Package fakegh installs a fake gh executable for tests. GitHub's state lives
// in files, so the control plane and agent processes share one fake.
package fakegh

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const script = `#!/bin/sh
dir=%q
printf '%%s\n' "$*" >> "$dir/calls"
printf '%%s\n' "$GH_TOKEN" >> "$dir/tokens"
if [ -f "$dir/fail" ]; then cat "$dir/fail" >&2; exit 1; fi
if [ -f "$dir/fail-on" ]; then
  pattern=$(head -n 1 "$dir/fail-on")
  case "$*" in *"$pattern"*) tail -n +2 "$dir/fail-on" >&2; exit 1;; esac
fi
show() { if [ -f "$1" ]; then cat "$1"; else echo "$2"; fi; }
# json_text prints what it reads as a JSON string. It escapes what a test's
# files hold: backslashes, quotes and newlines.
json_text() {
  { cat; printf x; } | sed 's/\\/\\\\/g; s/"/\\"/g' | awk 'BEGIN { ORS = "" } { text = text (NR > 1 ? "\\n" : "") $0 } END { sub(/x$/, "", text); print "\"" text "\"" }'
}
# entries prints each pull request of a list on a line of its own.
entries() {
  [ -f "$1" ] || return 0
  sed 's/^\[//; s/\]$//; s/},{/}\
{/g' "$1"
}
# into prints the entries that it reads which merge into the base $1, as a
# list. An entry with no baseRefName merges into main.
into() {
  awk -v base="$1" 'BEGIN { printf "[" }
    length($0) && (index($0, "\"baseRefName\":\"" base "\"") || (base == "main" && !index($0, "\"baseRefName\""))) { printf "%%s%%s", sep, $0; sep = "," }
    END { print "]" }'
}
# rebase gives the pull request $1 the base $2 in every list.
rebase() {
  for list in "$dir"/prlist-*; do
    [ -f "$list" ] || continue
    grep -q "\"number\":$1," "$list" || continue
    entries "$list" | sed "/\"number\":$1,/{
s/,\"baseRefName\":\"[^\"]*\"//
s/\"baseRefName\":\"[^\"]*\",//
s|}\$|,\"baseRefName\":\"$2\"}|
}" | awk 'BEGIN { printf "[" } length($0) { printf "%%s%%s", sep, $0; sep = "," } END { print "]" }' > "$list.new" && mv "$list.new" "$list"
  done
}
case "$1 $2" in
"repo clone")
  # gh repo clone REPO DIR -- GIT-FLAGS clones the remote the test set.
  target=$4
  shift 4
  if [ "$1" = -- ]; then shift; fi
  exec git clone "$@" "$(cat "$dir/remote")" "$target";;
"pr view")
  # A step names the branch, and the control plane names the number.
  case "$3" in
  *[!0-9]*)
    branch=$3
    file="$dir/prlist-$(printf %%s "$3" | tr / _)"
    number=$(sed -n 's/.*"number":\([0-9]*\).*/\1/p' "$file" 2>/dev/null);;
  *)
    branch=$(cat "$dir/pr-branch-$3" 2>/dev/null)
    file=$(grep -l "\"number\":$3," "$dir"/prlist-* 2>/dev/null | head -n 1)
    number=; [ -n "$file" ] && number=$3;;
  esac
  if [ -z "$number" ]; then
    case "$3" in
    *[!0-9]*) echo "no pull requests found for branch \"$3\"" >&2;;
    *) echo "GraphQL: Could not resolve to a PullRequest with the number of $3. (repository.pullRequest)" >&2;;
    esac
    exit 1
  fi
  # The head is the branch's tip on the test's remote, as on GitHub.
  head=
  if [ -n "$branch" ] && [ -f "$dir/remote" ]; then
    head=$(git ls-remote "$(cat "$dir/remote")" "refs/heads/$branch" | cut -f1)
  fi
  if [ -z "$head" ]; then head=fakehead; fi
  fork=false; if [ -f "$dir/pr-fork-$number" ]; then fork=true; fi
  case "$*" in
  *"--json reviewDecision"*)
    printf '{"reviewDecision":"%%s"}\n' "$(cat "$dir/review-decision" 2>/dev/null)";;
  *--json*)
    # GitHub reads a pull request into a branch with a merge queue as blocked.
    status=CLEAN; if [ -f "$dir/merge-queue" ]; then status=BLOCKED; fi
    # What the list holds of the pull request comes last, so it wins.
    entry=$(entries "$file" | grep "\"number\":$number," | head -n 1 | sed 's/^{//; s/}$//')
    printf '{"url":"https://github.com/owner/repo/pull/%%s","mergeStateStatus":"%%s","baseRefName":"main","headRefName":"%%s","isCrossRepository":%%s,"headRefOid":"%%s","mergeCommit":null,%%s}\n' "$number" "$status" "$branch" "$fork" "$head" "$entry";;
  *) echo "https://github.com/owner/repo/pull/$number";;
  esac
  exit 0;;
"pr list")
  head=
  base=
  while [ $# -gt 0 ]; do
    case "$1" in
    --head) head=$2;;
    --base) base=$2;;
    esac
    shift
  done
  file="$dir/prlist-$(printf %%s "$head" | tr / _)"
  if [ -z "$base" ]; then show "$file" '[]'; else entries "$file" | into "$base"; fi
  exit 0;;
"pr create")
  number=$(cat "$dir/next-pr")
  echo $((number + 1)) > "$dir/next-pr"
  branch=$(git branch --show-current)
  base=main
  while [ $# -gt 0 ]; do
    case "$1" in
    --head) branch=$2;;
    --base) base=$2;;
    --title) printf '%%s\n' "$2" > "$dir/pr-title-$number";;
    --body-file) if [ "$2" = - ]; then cat > "$dir/pr-body-$number"; else cp "$2" "$dir/pr-body-$number"; fi;;
    esac
    shift
  done
  # The branch keeps the pull requests that it has, into this base and others.
  list="$dir/prlist-$(printf %%s "$branch" | tr / _)"
  { entries "$list"; printf '{"number":%%s,"state":"OPEN","isCrossRepository":false,"baseRefName":"%%s"}\n' "$number" "$base"; } |
    awk 'BEGIN { printf "[" } length($0) { printf "%%s%%s", sep, $0; sep = "," } END { print "]" }' > "$list.new" && mv "$list.new" "$list"
  printf '%%s' "$branch" > "$dir/pr-branch-$number"
  # GitHub keeps the head as refs/pull/N/head, after the branch is gone too.
  if [ -f "$dir/remote" ]; then git -C "$(cat "$dir/remote")" update-ref "refs/pull/$number/head" "refs/heads/$branch" 2>/dev/null || true; fi
  echo "https://github.com/owner/repo/pull/$number"
  exit 0;;
"pr edit")
  number=$3
  while [ $# -gt 0 ]; do
    case "$1" in
    --title) printf '%%s\n' "$2" > "$dir/pr-title-$number";;
    --body-file) if [ "$2" = - ]; then cat > "$dir/pr-body-$number"; else cp "$2" "$dir/pr-body-$number"; fi;;
    --base) printf '%%s' "$2" > "$dir/pr-base-$number"; rebase "$number" "$2";;
    esac
    shift
  done
  exit 0;;
"pr checks")
  case "$*" in *--required*)
    if [ ! -f "$dir/required-checks" ]; then echo "no required checks reported on the 'jidoka/j_1' branch" >&2; exit 1; fi
    cat "$dir/required-checks"
    exit 0;;
  esac
  if [ "$(cat "$dir/checks" 2>/dev/null)" = none ]; then echo "no checks reported on the 'jidoka/j_1' branch" >&2; exit 1; fi
  show "$dir/checks" '[{"name":"test","bucket":"pass","link":"https://ci.example.test/1"}]'
  # gh exits 8 while checks are pending.
  if grep -q '"pending"' "$dir/checks" 2>/dev/null; then exit 8; fi
  exit 0;;
"pr update-branch")
  exit 0;;
"pr diff")
  show "$dir/diff-$3" ''
  exit 0;;
"pr merge")
  number=$3
  if [ -f "$dir/merge-refused-$number" ]; then cat "$dir/merge-refused-$number" >&2; exit 1; fi
  # A merge queue takes the pull request, and gh refuses to delete the branch.
  if [ -f "$dir/merge-queue" ]; then
    case "$*" in *--delete-branch*) echo 'X Cannot use -d or --delete-branch when merge queue enabled' >&2; exit 1;; esac
    : > "$dir/queued-$number"
    exit 0
  fi
  echo "$number" >> "$dir/merged"
  branch=$(cat "$dir/pr-branch-$number" 2>/dev/null)
  if [ -n "$branch" ] && [ -f "$dir/remote" ]; then git -C "$(cat "$dir/remote")" update-ref "refs/pull/$number/head" "refs/heads/$branch" 2>/dev/null || true; fi
  merge_sha=$(cat "$dir/merge-sha-$number" 2>/dev/null || true)
  if [ -z "$merge_sha" ]; then merge_sha="fakemergesha"; fi
  for list in "$dir"/prlist-*; do
    [ -f "$list" ] && sed -i.bak "s/\"number\":$number,\"state\":\"OPEN\"/\"number\":$number,\"state\":\"MERGED\",\"mergedAt\":\"2026-01-02T03:04:05Z\",\"mergeCommit\":{\"oid\":\"$merge_sha\"}/" "$list" && rm -f "$list.bak"
  done
  if [ -f "$dir/merge-lost-$number" ]; then cat "$dir/merge-lost-$number" >&2; exit 1; fi
  exit 0;;
"pr close")
  number=$3
  if grep -q "\"number\":$number,\"state\":\"MERGED\"" "$dir"/prlist-* 2>/dev/null; then
    echo "X Pull request owner/repo#$number can't be closed because it was already merged" >&2; exit 1
  fi
  echo "$number" >> "$dir/closed"
  for list in "$dir"/prlist-*; do
    [ -f "$list" ] && sed -i.bak "s/\"number\":$number,\"state\":\"OPEN\"/\"number\":$number,\"state\":\"CLOSED\",\"closedAt\":\"2026-01-02T03:04:05Z\"/" "$list" && rm -f "$list.bak"
  done
  exit 0;;
"pr comment")
  exit 0;;
esac
include=
slurp=
header=
method=GET
endpoint=
fields=
escapes=
while [ $# -gt 0 ]; do
  case "$1" in
  --include) include=true;;
  --slurp) slurp=true;;
  --allow-escape-sequences) escapes=true;;
  --method) method=$2; shift;;
  -H) header=$2; shift;;
  -f) fields="$fields$2
"; shift;;
  --input) input=$2; shift;;
  repos/*|user|user/*|users/*|graphql) endpoint=$1;;
  esac
  shift
done
# field prints the value of a -f key=value field.
field() { printf '%%s' "$fields" | sed -n "s/^$1=//p" | head -n 1; }
payload=
if [ "$input" = - ]; then payload=$(cat); fi
if [ "$method" != GET ]; then printf '%%s %%s %%s\n' "$method" "$endpoint" "$payload" >> "$dir/writes"; fi
# page prints the page a list request asks for: the list's own, else its
# every page, else an empty one. With --slurp, it prints a list of all the pages.
page() {
  if [ "$slurp" = true ]; then
    number=1
    printf '['
    while [ -f "$dir/$1-page-$number" ]; do
      if [ "$number" -gt 1 ]; then printf ','; fi
      cat "$dir/$1-page-$number"
      number=$((number + 1))
    done
    echo ']'
    return
  fi
  number=$(printf %%s "$endpoint" | sed -n 's/.*[?&]page=\([0-9]*\).*/\1/p')
  if [ "$include" = true ]; then
    printf 'HTTP/2.0 200 OK\r\n'
    if [ "$(show "$dir/$1-page-$((number + 1))" '[]')" != '[]' ]; then
      printf 'Link: <https://api.github.com/%%s>; rel="next"\r\n' "$endpoint"
    fi
    printf '\r\n'
  fi
  if [ -f "$dir/$1-page-$number" ]; then cat "$dir/$1-page-$number"; else show "$dir/$1-every-page" '[]'; fi
  for change in "$dir/$1-after-$number"-*; do
    if [ -d "$change" ]; then mv "$change"/* "$dir"/; rmdir "$change"; break; fi
  done
}
case "$method $endpoint" in
"GET user")
  if [ "$include" = true ]; then
    printf 'HTTP/2.0 200 OK\r\n'
    if [ -f "$dir/scopes" ]; then printf 'X-OAuth-Scopes: %%s\r\n' "$(cat "$dir/scopes")"; fi
    printf '\r\n'
  fi
  cat "$dir/user";;
"GET users/"*)
  # A login matches in any case, as on GitHub.
  file=$(grep -liF "\"login\":\"${endpoint#users/}\"" "$dir"/account-* 2>/dev/null | head -n 1)
  if [ -z "$file" ]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi
  cat "$file";;
"GET user/"*)
  file="$dir/account-${endpoint#user/}"
  if [ ! -f "$file" ]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi
  cat "$file";;
"GET repos/"*"/issues/comments?"*) page comments;;
"POST graphql")
  case "$fields" in *isInMergeQueue*)
    number=$(printf %%s "$fields" | sed -n 's/.*pullRequest(number: \([0-9]*\)).*/\1/p')
    enabled=false; if [ -f "$dir/merge-queue" ]; then enabled=true; fi
    queued=false; if [ -f "$dir/queued-$number" ]; then queued=true; fi
    printf '{"data":{"repository":{"pullRequest":{"isMergeQueueEnabled":%%s,"isInMergeQueue":%%s}}}}\n' "$enabled" "$queued"
    exit 0;;
  esac
  case "$fields" in *latestOpinionatedReviews*)
    show "$dir/approvals" '{"data":{"repository":{"pullRequest":{"baseRefName":"main","baseRef":null,"latestOpinionatedReviews":{"nodes":[]}}}}}'
    exit 0;;
  esac
  case "$fields" in *lastEditedAt*)
    number=$(printf %%s "$fields" | sed -n 's/.*issue(number: \([0-9]*\)).*/\1/p')
    show "$dir/issue-changed-$number" '{"data":{"repository":{"issue":{"lastEditedAt":null,"timelineItems":{"nodes":[]}}}}}'
    exit 0;;
  esac
  case "$fields" in *associatedPullRequests*)
    printf '{"data":{"repository":{"nameWithOwner":"owner/repo"'
    for name in $(printf '%%s' "$fields" | sed -n 's/^\(c[0-9]*\)=.*/\1/p'); do
      printf ',"%%s":%%s' "$name" "$(show "$dir/commit-prs-$(field "$name")" null)"
    done
    echo '}}}'
    exit 0;;
  esac
  # Commits and files come from the test's remote, as on GitHub. A query
  # with $expression reads a file's text, and one with $ref reads a commit
  # and the entry at each $pN.
  remote=$(cat "$dir/remote" 2>/dev/null)
  if [ -z "$remote" ]; then echo '{"data":{"repository":{"object":null}}}'; exit 0; fi
  repo() { git --git-dir "$remote" --literal-pathspecs "$@"; }
  expression=$(field expression)
  if [ -n "$expression" ]; then
    oid=$(repo rev-parse --verify --quiet --end-of-options "$expression")
    if [ -z "$oid" ]; then
      echo '{"data":{"repository":{"object":null}}}'
    elif [ "$(repo cat-file -t "$oid")" = blob ]; then
      printf '{"data":{"repository":{"object":{"oid":"%%s","text":%%s,"isTruncated":false}}}}\n' "$oid" "$(repo cat-file blob "$oid" | json_text)"
    else
      echo '{"data":{"repository":{"object":{}}}}'
    fi
    exit 0
  fi
  commit=$(repo rev-parse --verify --quiet --end-of-options "$(field ref)^{commit}")
  if [ -z "$commit" ]; then echo '{"data":{"repository":{"object":null}}}'; exit 0; fi
  object="\"oid\":\"$commit\""
  for name in $(printf '%%s' "$fields" | sed -n 's/^\(p[0-9]*\)=.*/\1/p'); do
    entry=$(repo ls-tree "$commit" -- "$(field "$name")")
    if [ -n "$entry" ]; then
      set -- $entry
      object="$object,\"$name\":{\"oid\":\"$3\",\"type\":\"$2\"}"
    else
      object="$object,\"$name\":null"
    fi
  done
  printf '{"data":{"repository":{"object":{%%s}}}}\n' "$object";;
"POST repos/"*"/comments")
  number=$(printf %%s "$endpoint" | sed -n 's/.*issues\/\([0-9]*\)\/comments/\1/p')
  printf '%%s\t%%s\n' "$number" "$payload" >> "$dir/posted"
  echo '{}';;
"POST repos/"*"/issues/"*"/labels")
  # An issue keeps each label put on it and taken off, in order.
  number=$(printf %%s "$endpoint" | sed -n 's/.*issues\/\([0-9]*\)\/labels/\1/p')
  printf '+%%s\n' "$payload" >> "$dir/labels-$number"
  echo '[]';;
"DELETE repos/"*"/labels/"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*issues\/\([0-9]*\)\/labels\/.*/\1/p')
  printf -- '-%%s\n' "${endpoint##*/labels/}" >> "$dir/labels-$number"
  echo '[]';;
"POST repos/"*"/labels")
  # GitHub refuses a color that is not six hex digits, and a second label
  # with a name.
  label=$payload
  name=$(printf %%s "$label" | sed -n 's/.*"name":"\([^"]*\)".*/\1/p')
  code=
  case "$(printf %%s "$label" | sed -n 's/.*"color":"\([^"]*\)".*/\1/p')" in
  [0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]) ;;
  *) code=invalid;;
  esac
  if grep -qF "\"name\":\"$name\"" "$dir/repo-labels" 2>/dev/null; then code=already_exists; fi
  if [ -n "$code" ]; then
    printf '{"message":"Validation Failed","errors":[{"resource":"Label","code":"%%s"}]}\ngh: Validation Failed (HTTP 422)\n' "$code" >&2; exit 1
  fi
  printf '%%s\n' "$label" >> "$dir/repo-labels"
  echo '{}';;
"GET repos/"*"/rules/branches/"*) show "$dir/rules" '[[]]';;
"PATCH repos/"*"/issues/"*|"POST repos/"*"/assignees")
  # GitHub answers an edit with the issue as the test set it.
  number=$(printf %%s "$endpoint" | sed -n 's/.*issues\/\([0-9]*\).*/\1/p')
  if [ -f "$dir/pr-branch-$number" ] && [ "$method" = POST ]; then
    # A pull request keeps its assignees, and GitHub leaves out an account it
    # cannot assign.
    login=$(printf %%s "$payload" | sed -n 's/.*\["\([^"]*\)"\].*/\1/p')
    if [ ! -f "$dir/cannot-assign" ]; then printf '%%s\n' "$login" >> "$dir/pr-assignees-$number"; fi
    printf '{"assignees":['
    separator=
    for login in $(cat "$dir/pr-assignees-$number" 2>/dev/null); do printf '%%s{"login":"%%s"}' "$separator" "$login"; separator=,; done
    echo ']}'
    exit 0
  fi
  show "$dir/issue-$number" '{}';;
"DELETE repos/"*"/git/refs/heads/"*)
  # A branch is gone once deleted, or when the test's remote lacks it.
  branch=${endpoint#*/git/refs/heads/}
  remote=$(cat "$dir/remote" 2>/dev/null)
  if grep -qxF "$branch" "$dir/deleted-branches" 2>/dev/null || { [ -n "$remote" ] && ! git -C "$remote" show-ref --verify --quiet "refs/heads/$branch"; }; then
    echo 'gh: Reference does not exist (HTTP 422)' >&2; exit 1
  fi
  if [ -n "$remote" ]; then git -C "$remote" update-ref -d "refs/heads/$branch"; fi
  printf '%%s\n' "$branch" >> "$dir/deleted-branches";;
"GET repos/"*"/permission")
  login=$(printf %%s "$endpoint" | sed -n 's/.*collaborators\/\(.*\)\/permission/\1/p')
  file=$(grep -liF "\"login\":\"$login\"" "$dir"/account-* 2>/dev/null | head -n 1)
  if [ -z "$file" ]; then echo "gh: $login is not a user (HTTP 404)" >&2; exit 1; fi
  level=$(cat "$dir/permission-${file##*/account-}" 2>/dev/null || echo none)
  answer="{\"permission\":\"$level\",\"role_name\":\"a custom role\",\"user\":$(cat "$file")}"
  etag="W/\"$(printf %%s "$answer" | cksum | cut -d ' ' -f 1)\""
  if [ "$header" = "If-None-Match: $etag" ]; then
    printf 'HTTP/2.0 304 Not Modified\r\nEtag: %%s\r\n\r\n' "$etag"; echo 'gh: HTTP 304' >&2; exit 1
  fi
  if [ "$include" = true ]; then printf 'HTTP/2.0 200 OK\r\nEtag: %%s\r\n\r\n' "$etag"; fi
  printf '%%s\n' "$answer";;
"GET repos/"*"/pulls/"*"/commits"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*pulls\/\([0-9]*\)\/commits.*/\1/p')
  page "commits-$number";;
"GET repos/"*"/pulls/"*"/reviews"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*pulls\/\([0-9]*\)\/reviews.*/\1/p')
  page "reviews-$number";;
"GET repos/"*"/pulls/"*"/comments"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*pulls\/\([0-9]*\)\/comments.*/\1/p')
  page "review-comments-$number";;
"GET repos/"*"/issues/"*"/comments"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*issues\/\([0-9]*\)\/comments.*/\1/p')
  page "issue-comments-$number";;
"GET repos/"*"/commits/"*"/check-runs?"*)
  # Every run is on the one page, as --slurp prints pages.
  runs=
  for file in "$dir"/check-run-*; do
    if [ -f "$file" ]; then runs="$runs${runs:+,}$(cat "$file")"; fi
  done
  printf '[{"check_runs":[%%s]}]\n' "$runs";;
"GET repos/"*"/check-runs/"*"/annotations?"*)
  id=$(printf %%s "$endpoint" | sed -n 's/.*check-runs\/\([0-9]*\)\/.*/\1/p')
  page "annotations-$id";;
"POST repos/"*"/actions/jobs/"*"/rerun") ;;
"GET repos/"*"/actions/jobs/"*"/logs")
  id=$(printf %%s "$endpoint" | sed -n 's/.*jobs\/\([0-9]*\)\/.*/\1/p')
  if [ ! -f "$dir/job-log-$id" ]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi
  if [ -z "$escapes" ] && grep -q "$(printf '\033')" "$dir/job-log-$id"; then
    echo 'the response contains terminal escape sequences; pass --allow-escape-sequences to output it anyway' >&2; exit 1
  fi
  cat "$dir/job-log-$id";;
"GET repos/"*"/actions/jobs/"*)
  if [ ! -f "$dir/job-${endpoint##*/}" ]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi
  cat "$dir/job-${endpoint##*/}";;
"GET repos/"*"/git/ref/heads/"*)
  # With no remote, every branch that no call deleted is there.
  branch=${endpoint#*/git/ref/heads/}
  remote=$(cat "$dir/remote" 2>/dev/null)
  if grep -qxF "$branch" "$dir/deleted-branches" 2>/dev/null || { [ -n "$remote" ] && ! git -C "$remote" show-ref --verify --quiet "refs/heads/$branch"; }; then
    echo 'gh: Not Found (HTTP 404)' >&2; exit 1
  fi
  printf '{"ref":"refs/heads/%%s"}\n' "$branch";;
"GET repos/"*"/branches/"*) show "$dir/branch" '{"protected":true}';;
"GET repos/"*"/git/commits/"*|"GET repos/"*"/compare/"*)
  # Commits come from the test's remote, as on GitHub.
  remote=$(cat "$dir/remote" 2>/dev/null)
  answer=
  case "$endpoint" in
  */git/commits/*)
    line=$([ -n "$remote" ] && git -C "$remote" rev-list --parents -n 1 --end-of-options "${endpoint##*/}" 2>/dev/null)
    if [ -n "$line" ]; then
      set -- $line
      answer="{\"sha\":\"$1\",\"parents\":["
      shift
      separator=
      for parent in "$@"; do answer="$answer$separator{\"sha\":\"$parent\"}"; separator=,; done
      answer="$answer]}"
    fi;;
  *)
    basehead=${endpoint##*/compare/}
    ahead=$([ -n "$remote" ] && git -C "$remote" rev-list --count --end-of-options "refs/heads/${basehead%%%%...*}..${basehead##*...}" 2>/dev/null)
    if [ -n "$ahead" ]; then answer="{\"ahead_by\":$ahead}"; fi;;
  esac
  if [ -z "$answer" ]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi
  printf '%%s\n' "$answer";;
"GET repos/"*"/issues?"*) page issues;;
"GET repos/"*"/pulls?"*) page pulls;;
"GET repos/"*"/issues/"*"/timeline?"*) page "timeline-$(printf %%s "$endpoint" | sed -n 's/.*issues\/\([0-9]*\)\/timeline.*/\1/p')";;
"GET repos/"*"/issues/"*)
  number=${endpoint##*/}
  if [ "$(cat "$dir/issue-$number" 2>/dev/null)" = missing ]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi
  show "$dir/issue-$number" '{"title":"An issue","body":"The issue text"}';;
"GET repos/"*) show "$dir/repository" '{"default_branch":"main","permissions":{"admin":false}}';;
*) echo "fake gh: unknown call: $method $endpoint" >&2; exit 1;;
esac
`

type Post struct {
	Number int
	Body   string
}

type GitHub struct {
	t   testing.TB
	dir string
}

func Install(t testing.TB, login string) *GitHub {
	t.Helper()
	dir := t.TempDir()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), fmt.Appendf(nil, script, dir), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	github := &GitHub{t: t, dir: dir}
	github.write("user", map[string]string{"login": login})
	github.writeText("next-pr", "7\n")
	return github
}

func (g *GitHub) writeText(name, body string) {
	g.t.Helper()
	// A rename is atomic, so a gh process never reads half a file.
	temporary := filepath.Join(g.dir, "."+name+".tmp")
	if err := os.WriteFile(temporary, []byte(body), 0o600); err != nil {
		g.t.Fatal(err)
	}
	if err := os.Rename(temporary, filepath.Join(g.dir, name)); err != nil {
		g.t.Fatal(err)
	}
}

func (g *GitHub) write(name string, value any) {
	g.t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		g.t.Fatal(err)
	}
	g.writeText(name, string(body))
}

func (g *GitHub) read(name string) string {
	body, err := os.ReadFile(filepath.Join(g.dir, name))
	if err != nil && !os.IsNotExist(err) {
		g.t.Fatal(err)
	}
	return string(body)
}

func (g *GitHub) SetAccount(id int64, login string) {
	g.t.Helper()
	g.write("account-"+strconv.FormatInt(id, 10), map[string]any{"id": id, "login": login, "type": "User"})
}

func (g *GitHub) SetPermission(id int64, permission string) {
	g.t.Helper()
	g.writeText("permission-"+strconv.FormatInt(id, 10), permission)
}

func (g *GitHub) SetIssue(number int, title, body string) {
	g.t.Helper()
	g.write("issue-"+strconv.Itoa(number), map[string]string{"title": title, "body": body})
}

func (g *GitHub) SetIssueChanged(number int, body, title time.Time) {
	g.t.Helper()
	var edited *time.Time
	if !body.IsZero() {
		edited = &body
	}
	renames := []map[string]any{}
	if !title.IsZero() {
		renames = append(renames, map[string]any{"createdAt": title})
	}
	issue := map[string]any{"lastEditedAt": edited, "timelineItems": map[string]any{"nodes": renames}}
	g.write("issue-changed-"+strconv.Itoa(number), map[string]any{"data": map[string]any{"repository": map[string]any{"issue": issue}}})
}

func (g *GitHub) SetIssueFields(number int, fields map[string]any) {
	g.t.Helper()
	g.write("issue-"+strconv.Itoa(number), fields)
}

func (g *GitHub) SetPage(list string, page int, items ...map[string]any) {
	g.t.Helper()
	name := list + "-page-" + strconv.Itoa(page)
	if page == 0 {
		name = list + "-every-page"
	}
	g.write(name, append([]map[string]any{}, items...))
}

// ChangePagesAfter changes a list right after GitHub next answers with page. The
// first of pages is then page 1. Calls for the same page wait for each other:
// each answer makes one change.
func (g *GitHub) ChangePagesAfter(list string, page int, pages ...[]map[string]any) {
	g.t.Helper()
	prefix := fmt.Sprintf("%s-after-%d-", list, page)
	waiting, err := filepath.Glob(filepath.Join(g.dir, prefix+"*"))
	if err != nil {
		g.t.Fatal(err)
	}
	change := fmt.Sprintf("%s%03d", prefix, len(waiting))
	if err := os.Mkdir(filepath.Join(g.dir, change), 0o700); err != nil {
		g.t.Fatal(err)
	}
	for index, items := range pages {
		name := fmt.Sprintf("%s-page-%d", list, index+1)
		g.write(name+"-changed", append([]map[string]any{}, items...))
		if err := os.Rename(filepath.Join(g.dir, name+"-changed"), filepath.Join(g.dir, change, name)); err != nil {
			g.t.Fatal(err)
		}
	}
}

func (g *GitHub) Writes() []string { return lines(g.read("writes")) }

func (g *GitHub) SetIssuePR(number int) {
	g.t.Helper()
	g.write("issue-"+strconv.Itoa(number), map[string]any{"title": "A PR", "body": "PR text", "pull_request": map[string]string{"url": "x"}})
}

func (g *GitHub) RemoveIssue(number int) {
	g.t.Helper()
	g.writeText("issue-"+strconv.Itoa(number), "missing")
}

func (g *GitHub) SetBranchPR(branch string, number int, state string, fork bool) {
	g.t.Helper()
	g.write("prlist-"+strings.ReplaceAll(branch, "/", "_"), []map[string]any{{"number": number, "state": state, "isCrossRepository": fork}})
	g.writeText("pr-branch-"+strconv.Itoa(number), branch)
	if fork {
		g.writeText("pr-fork-"+strconv.Itoa(number), "")
	}
}

// AddBranchPR adds a pull request from a branch into base to those that the
// branch has. SetBranchPR sets the only one, into main.
func (g *GitHub) AddBranchPR(branch, base string, number int, state string) {
	g.t.Helper()
	name := "prlist-" + strings.ReplaceAll(branch, "/", "_")
	var list []map[string]any
	if body, err := os.ReadFile(filepath.Join(g.dir, name)); err == nil {
		if err := json.Unmarshal(body, &list); err != nil {
			g.t.Fatal(err)
		}
	}
	g.write(name, append(list, map[string]any{"number": number, "state": state, "isCrossRepository": false, "baseRefName": base}))
	g.writeText("pr-branch-"+strconv.Itoa(number), branch)
}

func (g *GitHub) SetBranchPRs(branch string, list []map[string]any) {
	g.t.Helper()
	g.write("prlist-"+strings.ReplaceAll(branch, "/", "_"), list)
}

func (g *GitHub) SetMergeSHA(number int, sha string) {
	g.t.Helper()
	g.writeText("merge-sha-"+strconv.Itoa(number), sha)
}

// SetMergeQueue gives the base branch a merge queue.
func (g *GitHub) SetMergeQueue() {
	g.t.Helper()
	g.writeText("merge-queue", "")
}

func (g *GitHub) Queued(number int) bool {
	_, err := os.Stat(filepath.Join(g.dir, "queued-"+strconv.Itoa(number)))
	return err == nil
}

// MergeFromQueue merges a queued pull request with a commit of the queue's
// own, as GitHub's merge queue does.
func (g *GitHub) MergeFromQueue(number int, sha string) {
	g.t.Helper()
	g.leaveQueue(number)
	g.rewriteLists(number, fmt.Sprintf(`"number":%d,"state":"MERGED","mergedAt":"2026-01-02T03:04:05Z","mergeCommit":{"oid":%q}`, number, sha))
}

// RemoveFromQueue takes a pull request out of the queue, as the queue does
// when a check fails on the commit it built.
func (g *GitHub) RemoveFromQueue(number int) {
	g.t.Helper()
	g.leaveQueue(number)
}

func (g *GitHub) leaveQueue(number int) {
	g.t.Helper()
	if err := os.Remove(filepath.Join(g.dir, "queued-"+strconv.Itoa(number))); err != nil {
		g.t.Fatal(err)
	}
}

func (g *GitHub) rewriteLists(number int, merged string) {
	g.t.Helper()
	lists, err := filepath.Glob(filepath.Join(g.dir, "prlist-*"))
	if err != nil {
		g.t.Fatal(err)
	}
	open := fmt.Sprintf(`"number":%d,"state":"OPEN"`, number)
	for _, list := range lists {
		body := g.read(filepath.Base(list))
		if strings.Contains(body, open) {
			g.writeText(filepath.Base(list), strings.Replace(body, open, merged, 1))
		}
	}
}

// FailMerge makes gh pr merge of the pull request fail with message. With
// lands, the merge lands first, as when GitHub loses the answer.
func (g *GitHub) FailMerge(number int, message string, lands bool) {
	g.t.Helper()
	name := "merge-refused-"
	if lands {
		name = "merge-lost-"
	}
	g.writeText(name+strconv.Itoa(number), message+"\n")
}

func (g *GitHub) SetReviews(number int, reviews ...map[string]any) {
	g.t.Helper()
	g.SetPage("reviews-"+strconv.Itoa(number), 1, reviews...)
}

func (g *GitHub) SetReviewComments(number int, comments ...map[string]any) {
	g.t.Helper()
	g.SetPage("review-comments-"+strconv.Itoa(number), 1, comments...)
}

func (g *GitHub) SetIssueComments(number int, comments ...map[string]any) {
	g.t.Helper()
	g.SetPage("issue-comments-"+strconv.Itoa(number), 1, comments...)
}

func (g *GitHub) SetCommits(number int, commits ...map[string]any) {
	g.t.Helper()
	g.SetPage("commits-"+strconv.Itoa(number), 1, commits...)
}

func (g *GitHub) SetDiff(number int, diff string) {
	g.t.Helper()
	g.writeText("diff-"+strconv.Itoa(number), diff)
}

func (g *GitHub) SetAccess(protected, admin bool) {
	g.t.Helper()
	g.write("branch", map[string]bool{"protected": protected})
	g.write("repository", map[string]any{"default_branch": "main", "permissions": map[string]bool{"admin": admin}})
}

func (g *GitHub) SetRepository(fields map[string]any) {
	g.t.Helper()
	g.write("repository", fields)
}

func (g *GitHub) Fail(message string) {
	g.t.Helper()
	g.writeText("fail", message+"\n")
}

func (g *GitHub) FailOn(pattern, message string) {
	g.t.Helper()
	g.writeText("fail-on", pattern+"\n"+message+"\n")
}

func (g *GitHub) Recover() {
	g.t.Helper()
	for _, name := range []string{"fail", "fail-on"} {
		if err := os.Remove(filepath.Join(g.dir, name)); err != nil && !os.IsNotExist(err) {
			g.t.Fatal(err)
		}
	}
}

func (g *GitHub) SetRemote(remote string) {
	g.t.Helper()
	g.writeText("remote", remote)
}

func (g *GitHub) Calls() []string { return lines(g.read("calls")) }

func (g *GitHub) Tokens() []string { return lines(g.read("tokens")) }

func (g *GitHub) Posted() []Post {
	g.t.Helper()
	posts := []Post{}
	for _, line := range lines(g.read("posted")) {
		number, body, _ := strings.Cut(line, "\t")
		parsed, err := strconv.Atoi(number)
		if err != nil {
			g.t.Fatalf("posted line %q: %v", line, err)
		}
		var payload struct {
			Body string `json:"body"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			g.t.Fatalf("posted line %q: %v", line, err)
		}
		posts = append(posts, Post{Number: parsed, Body: payload.Body})
	}
	return posts
}

func (g *GitHub) SetChecks(checks []map[string]string) {
	g.t.Helper()
	g.write("checks", checks)
}

func (g *GitHub) SetRequiredChecks(checks []map[string]string) {
	g.t.Helper()
	g.write("required-checks", checks)
}

func (g *GitHub) SetReviewDecision(decision string) {
	g.t.Helper()
	g.writeText("review-decision", decision)
}

func (g *GitHub) SetCheckRun(id int64, fields map[string]any, annotations ...map[string]any) {
	g.t.Helper()
	run := map[string]any{"id": id}
	maps.Copy(run, fields)
	g.write("check-run-"+strconv.FormatInt(id, 10), run)
	const pageSize = 100
	for page := 1; len(annotations) > 0; page++ {
		size := min(pageSize, len(annotations))
		g.SetPage("annotations-"+strconv.FormatInt(id, 10), page, annotations[:size]...)
		annotations = annotations[size:]
	}
}

func (g *GitHub) SetJob(id int64, log string, steps ...map[string]any) {
	g.t.Helper()
	g.write("job-"+strconv.FormatInt(id, 10), map[string]any{"id": id, "steps": steps})
	g.writeText("job-log-"+strconv.FormatInt(id, 10), log)
}

func (g *GitHub) SetApprovals(protection, rulesets int, by ...int64) {
	g.t.Helper()
	reviews := []map[string]any{}
	for _, id := range by {
		reviews = append(reviews, map[string]any{"state": "APPROVED", "author": map[string]any{"databaseId": id}})
	}
	pull := map[string]any{"baseRefName": "main", "baseRef": map[string]any{"refUpdateRule": nil}, "latestOpinionatedReviews": map[string]any{"nodes": reviews}}
	if protection > 0 {
		pull["baseRef"] = map[string]any{"refUpdateRule": map[string]int{"requiredApprovingReviewCount": protection}}
	}
	g.write("approvals", map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": pull}}})
	rules := []map[string]any{{"type": "deletion"}}
	if rulesets > 0 {
		rules = append(rules, map[string]any{"type": "pull_request", "parameters": map[string]int{"required_approving_review_count": rulesets}})
	}
	g.setRules(func(kind any) bool { return kind != "required_status_checks" }, rules)
}

// SetRequiredRules sets the names of the checks that the classic branch
// protection and the rulesets require, apart from the checks that ran. A
// required check can thus have no run. Then gh pr checks --required leaves it
// out, as the real gh does.
func (g *GitHub) SetRequiredRules(protection, rulesets []string) {
	g.t.Helper()
	var rules []map[string]any
	if len(rulesets) > 0 {
		var checks []map[string]any
		for _, name := range rulesets {
			checks = append(checks, map[string]any{"context": name, "integration_id": 15368})
		}
		rules = append(rules, map[string]any{"type": "required_status_checks", "parameters": map[string]any{"strict_required_status_checks_policy": false, "required_status_checks": checks}})
	}
	g.setRules(func(kind any) bool { return kind == "required_status_checks" }, rules)
	branch := map[string]any{"protected": true}
	if found := g.read("branch"); found != "" {
		if err := json.Unmarshal([]byte(found), &branch); err != nil {
			g.t.Fatal(err)
		}
	}
	delete(branch, "protection")
	if len(protection) > 0 {
		// GitHub lists the names in contexts and again in checks.
		var checks []map[string]any
		for _, name := range protection {
			checks = append(checks, map[string]any{"context": name, "app_id": nil})
		}
		branch["protected"] = true
		branch["protection"] = map[string]any{"enabled": true, "required_status_checks": map[string]any{"enforcement_level": "everyone", "contexts": protection, "checks": checks}}
	}
	g.write("branch", branch)
}

// setRules puts rules in the place of the rules whose type replaced picks.
func (g *GitHub) setRules(replaced func(kind any) bool, rules []map[string]any) {
	g.t.Helper()
	var pages [][]map[string]any
	if found := g.read("rules"); found != "" {
		if err := json.Unmarshal([]byte(found), &pages); err != nil {
			g.t.Fatal(err)
		}
	}
	var kept []map[string]any
	for _, rule := range slices.Concat(pages...) {
		if !replaced(rule["type"]) {
			kept = append(kept, rule)
		}
	}
	g.write("rules", [][]map[string]any{append(kept, rules...)})
}

func (g *GitHub) RefuseAssignees() {
	g.t.Helper()
	g.writeText("cannot-assign", "")
}

func (g *GitHub) Assignees(number int) []string {
	return lines(g.read("pr-assignees-" + strconv.Itoa(number)))
}

func (g *GitHub) SetNoChecks() {
	g.t.Helper()
	g.writeText("checks", "none")
}

func (g *GitHub) Merged() []string { return lines(g.read("merged")) }

func (g *GitHub) Closed() []string { return lines(g.read("closed")) }

func (g *GitHub) DeletedBranches() []string { return lines(g.read("deleted-branches")) }

func (g *GitHub) PRBody(number int) string { return g.read("pr-body-" + strconv.Itoa(number)) }

func (g *GitHub) PRTitle(number int) string {
	return strings.TrimSuffix(g.read("pr-title-"+strconv.Itoa(number)), "\n")
}

func (g *GitHub) PRBase(number int) string { return g.read("pr-base-" + strconv.Itoa(number)) }

type Label struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

func (g *GitHub) RepoLabels() []Label {
	g.t.Helper()
	var labels []Label
	for _, line := range lines(g.read("repo-labels")) {
		var label Label
		if err := json.Unmarshal([]byte(line), &label); err != nil {
			g.t.Fatalf("label %q: %v", line, err)
		}
		labels = append(labels, label)
	}
	return labels
}

func (g *GitHub) Labels(number int) []string {
	g.t.Helper()
	var labels []string
	for _, line := range lines(g.read("labels-" + strconv.Itoa(number))) {
		var added struct{ Labels []string }
		if escaped, removed := strings.CutPrefix(line, "-"); removed {
			name, _ := url.PathUnescape(escaped)
			labels = slices.DeleteFunc(labels, func(on string) bool { return on == name })
		} else if err := json.Unmarshal([]byte(line[1:]), &added); err != nil {
			g.t.Fatalf("added labels %q: %v", line, err)
		} else {
			labels = append(labels, slices.DeleteFunc(added.Labels, func(name string) bool { return slices.Contains(labels, name) })...)
		}
	}
	return labels
}

func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

func (g *GitHub) SetScopes(scopes string) {
	g.t.Helper()
	g.writeText("scopes", scopes)
}
