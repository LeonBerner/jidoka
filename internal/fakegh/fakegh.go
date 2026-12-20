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
  if [ -z "$number" ]; then echo "no pull requests found for branch \"$3\"" >&2; exit 1; fi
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
    state=$(sed -n 's/.*"number":'"$number"',"state":"\([A-Z]*\)".*/\1/p' "$file")
    merge_sha=$(sed -n 's/.*"mergeCommit":{"oid":"\([^"]*\)"}.*/\1/p' "$file")
    if [ "$state" = MERGED ] && [ -n "$merge_sha" ]; then
      printf '{"number":%%s,"url":"https://github.com/owner/repo/pull/%%s","state":"%%s","mergeStateStatus":"CLEAN","baseRefName":"main","headRefName":"%%s","isCrossRepository":%%s,"headRefOid":"%%s","mergeCommit":{"oid":"%%s"}}\n' "$number" "$number" "$state" "$branch" "$fork" "$head" "$merge_sha"
    else
      printf '{"number":%%s,"url":"https://github.com/owner/repo/pull/%%s","state":"%%s","mergeStateStatus":"CLEAN","baseRefName":"main","headRefName":"%%s","isCrossRepository":%%s,"headRefOid":"%%s","mergeCommit":null}\n' "$number" "$number" "$state" "$branch" "$fork" "$head"
    fi;;
  *) echo "https://github.com/owner/repo/pull/$number";;
  esac
  exit 0;;
"pr list")
  head=
  while [ $# -gt 0 ]; do if [ "$1" = --head ]; then head=$2; fi; shift; done
  show "$dir/prlist-$(printf %%s "$head" | tr / _)" '[]'
  exit 0;;
"pr create")
  number=$(cat "$dir/next-pr")
  echo $((number + 1)) > "$dir/next-pr"
  branch=$(git branch --show-current)
  while [ $# -gt 0 ]; do
    case "$1" in
    --head) branch=$2;;
    --title) printf '%%s\n' "$2" > "$dir/pr-title-$number";;
    --body-file) if [ "$2" = - ]; then cat > "$dir/pr-body-$number"; else cp "$2" "$dir/pr-body-$number"; fi;;
    esac
    shift
  done
  printf '[{"number":%%s,"state":"OPEN","isCrossRepository":false}]' "$number" > "$dir/prlist-$(printf %%s "$branch" | tr / _)"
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
    --base) printf '%%s' "$2" > "$dir/pr-base-$number";;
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
  echo "$number" >> "$dir/merged"
  branch=$(cat "$dir/pr-branch-$number" 2>/dev/null)
  if [ -n "$branch" ] && [ -f "$dir/remote" ]; then git -C "$(cat "$dir/remote")" update-ref "refs/pull/$number/head" "refs/heads/$branch" 2>/dev/null || true; fi
  merge_sha=$(cat "$dir/merge-sha-$number" 2>/dev/null || true)
  if [ -z "$merge_sha" ]; then merge_sha="fakemergesha"; fi
  for list in "$dir"/prlist-*; do
    [ -f "$list" ] && sed -i.bak "s/\"number\":$number,\"state\":\"OPEN\"/\"number\":$number,\"state\":\"MERGED\",\"mergedAt\":\"2026-01-02T03:04:05Z\",\"mergeCommit\":{\"oid\":\"$merge_sha\"}/" "$list" && rm -f "$list.bak"
  done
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
header=
method=GET
endpoint=
fields=
escapes=
while [ $# -gt 0 ]; do
  case "$1" in
  --include) include=true;;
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
# every page, else an empty one.
page() {
  number=$(printf %%s "$endpoint" | sed -n 's/.*[?&]page=\([0-9]*\).*/\1/p')
  if [ -f "$dir/$1-page-$number" ]; then cat "$dir/$1-page-$number"; else show "$dir/$1-every-page" '[]'; fi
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
  case "$fields" in *latestOpinionatedReviews*)
    show "$dir/approvals" '{"data":{"repository":{"pullRequest":{"baseRefName":"main","baseRef":null,"latestOpinionatedReviews":{"nodes":[]}}}}}'
    exit 0;;
  esac
  case "$fields" in *lastEditedAt*)
    number=$(printf %%s "$fields" | sed -n 's/.*issue(number: \([0-9]*\)).*/\1/p')
    show "$dir/issue-changed-$number" '{"data":{"repository":{"issue":{"lastEditedAt":null,"timelineItems":{"nodes":[]}}}}}'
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
  show "$dir/commits-$number" '[[]]';;
"GET repos/"*"/pulls/"*"/reviews"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*pulls\/\([0-9]*\)\/reviews.*/\1/p')
  show "$dir/reviews-$number" '[[]]';;
"GET repos/"*"/pulls/"*"/comments"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*pulls\/\([0-9]*\)\/comments.*/\1/p')
  show "$dir/review-comments-$number" '[[]]';;
"GET repos/"*"/issues/"*"/comments"*)
  number=$(printf %%s "$endpoint" | sed -n 's/.*issues\/\([0-9]*\)\/comments.*/\1/p')
  show "$dir/issue-comments-$number" '[[]]';;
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

// GitHub is one fake repository at owner/repo.
type GitHub struct {
	t   testing.TB
	dir string
}

// The fake's token belongs to login.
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

// Setting an account with an ID GitHub has renames that account.
func (g *GitHub) SetAccount(id int64, login string) {
	g.t.Helper()
	g.write("account-"+strconv.FormatInt(id, 10), map[string]any{"id": id, "login": login, "type": "User"})
}

// SetPermission sets what the account with an ID may do on every repository:
// none, read, write or admin. An account has none until it is set.
func (g *GitHub) SetPermission(id int64, permission string) {
	g.t.Helper()
	g.writeText("permission-"+strconv.FormatInt(id, 10), permission)
}

func (g *GitHub) SetIssue(number int, title, body string) {
	g.t.Helper()
	g.write("issue-"+strconv.Itoa(number), map[string]string{"title": title, "body": body})
}

// SetIssueChanged sets when an issue's body was last edited and when its title
// last changed. A zero time is never.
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

// SetIssueFields sets all GitHub answers for an issue, such as its state, labels,
// assignees and status. An edit of the issue answers with it too.
func (g *GitHub) SetIssueFields(number int, fields map[string]any) {
	g.t.Helper()
	g.write("issue-"+strconv.Itoa(number), fields)
}

// SetPage sets one page of a REST list. The lists are these:
// "issues" for a repository's issues, "timeline-<number>" for an issue's
// timeline, and "comments" for the comments on a repository's issues. Page 0
// sets every page, for a list longer than any reader reads.
func (g *GitHub) SetPage(list string, page int, items ...map[string]any) {
	g.t.Helper()
	name := list + "-page-" + strconv.Itoa(page)
	if page == 0 {
		name = list + "-every-page"
	}
	g.write(name, append([]map[string]any{}, items...))
}

// Writes returns each API call that was not a read, oldest first, as its method,
// endpoint and JSON body.
func (g *GitHub) Writes() []string { return lines(g.read("writes")) }

// SetIssuePR makes an issue number belong to a PR.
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

func (g *GitHub) SetBranchPRs(branch string, list []map[string]any) {
	g.t.Helper()
	g.write("prlist-"+strings.ReplaceAll(branch, "/", "_"), list)
}

func (g *GitHub) SetMergeSHA(number int, sha string) {
	g.t.Helper()
	g.writeText("merge-sha-"+strconv.Itoa(number), sha)
}

// SetReviews sets a PR's reviews, as GitHub's REST API lists them.
func (g *GitHub) SetReviews(number int, reviews ...map[string]any) {
	g.t.Helper()
	g.write("reviews-"+strconv.Itoa(number), [][]map[string]any{reviews})
}

// SetReviewComments sets the comments on a PR's diff, as GitHub's REST API
// lists them.
func (g *GitHub) SetReviewComments(number int, comments ...map[string]any) {
	g.t.Helper()
	g.write("review-comments-"+strconv.Itoa(number), [][]map[string]any{comments})
}

// SetIssueComments sets the comments on an issue or PR, as GitHub's REST API
// lists them.
func (g *GitHub) SetIssueComments(number int, comments ...map[string]any) {
	g.t.Helper()
	g.write("issue-comments-"+strconv.Itoa(number), [][]map[string]any{comments})
}

// SetCommits sets a PR's commits, as GitHub's REST API lists them.
func (g *GitHub) SetCommits(number int, commits ...map[string]any) {
	g.t.Helper()
	g.write("commits-"+strconv.Itoa(number), [][]map[string]any{commits})
}

// SetDiff sets what gh pr diff prints for a PR.
func (g *GitHub) SetDiff(number int, diff string) {
	g.t.Helper()
	g.writeText("diff-"+strconv.Itoa(number), diff)
}

func (g *GitHub) SetAccess(protected, admin bool) {
	g.t.Helper()
	g.write("branch", map[string]bool{"protected": protected})
	g.write("repository", map[string]any{"default_branch": "main", "permissions": map[string]bool{"admin": admin}})
}

// SetRepository sets fields of the repository's API answer, such as its merge
// settings.
func (g *GitHub) SetRepository(fields map[string]any) {
	g.t.Helper()
	g.write("repository", fields)
}

func (g *GitHub) Fail(message string) {
	g.t.Helper()
	g.writeText("fail", message+"\n")
}

// FailOn makes calls whose command line contains pattern fail with this error
// text.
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

// SetRemote makes gh repo clone clone this Git remote.
func (g *GitHub) SetRemote(remote string) {
	g.t.Helper()
	g.writeText("remote", remote)
}

func (g *GitHub) Calls() []string { return lines(g.read("calls")) }

// Tokens returns the GH_TOKEN each gh call so far had, in the order of Calls.
func (g *GitHub) Tokens() []string { return lines(g.read("tokens")) }

// Posted is oldest first.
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

// SetChecks sets what gh pr checks --json prints.
func (g *GitHub) SetChecks(checks []map[string]string) {
	g.t.Helper()
	g.write("checks", checks)
}

// SetRequiredChecks sets the checks the base branch's rules require. There are
// none until it is called.
func (g *GitHub) SetRequiredChecks(checks []map[string]string) {
	g.t.Helper()
	g.write("required-checks", checks)
}

// SetReviewDecision sets GitHub's reviewDecision for every pull request, such as
// REVIEW_REQUIRED. It is empty until it is called, as when no review is required.
func (g *GitHub) SetReviewDecision(decision string) {
	g.t.Helper()
	g.writeText("review-decision", decision)
}

// SetCheckRun puts a check run on every commit, with its annotations.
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

// SetJob sets a GitHub Actions job's steps and log.
func (g *GitHub) SetJob(id int64, log string, steps ...map[string]any) {
	g.t.Helper()
	g.write("job-"+strconv.FormatInt(id, 10), map[string]any{"id": id, "steps": steps})
	g.writeText("job-log-"+strconv.FormatInt(id, 10), log)
}

// SetApprovals sets the IDs of the people with write access whose approvals of
// every pull request stand. It also sets how many approvals the branch
// protection rule and the rulesets of the base branch want.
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
	g.write("rules", [][]map[string]any{rules})
}

// RefuseAssignees makes GitHub leave out every account a pull request would be
// assigned to, as it does one that cannot read the repository.
func (g *GitHub) RefuseAssignees() {
	g.t.Helper()
	g.writeText("cannot-assign", "")
}

// Assignees are the logins a pull request was assigned to, in order.
func (g *GitHub) Assignees(number int) []string {
	return lines(g.read("pr-assignees-" + strconv.Itoa(number)))
}

// SetNoChecks makes gh pr checks say no checks were reported.
func (g *GitHub) SetNoChecks() {
	g.t.Helper()
	g.writeText("checks", "none")
}

func (g *GitHub) Merged() []string { return lines(g.read("merged")) }

func (g *GitHub) Closed() []string { return lines(g.read("closed")) }

// DeletedBranches are oldest first.
func (g *GitHub) DeletedBranches() []string { return lines(g.read("deleted-branches")) }

// PRBody is the body a step last gave pr create or pr edit.
func (g *GitHub) PRBody(number int) string { return g.read("pr-body-" + strconv.Itoa(number)) }

// PRTitle is the title a step last gave pr create or pr edit.
func (g *GitHub) PRTitle(number int) string {
	return strings.TrimSuffix(g.read("pr-title-"+strconv.Itoa(number)), "\n")
}

// PRBase is the base a step last gave pr edit, or empty.
func (g *GitHub) PRBase(number int) string { return g.read("pr-base-" + strconv.Itoa(number)) }

type Label struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// RepoLabels are oldest first.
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

// Labels are in the order they went on.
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

// SetScopes sets the X-OAuth-Scopes header of API answers.
func (g *GitHub) SetScopes(scopes string) {
	g.t.Helper()
	g.writeText("scopes", scopes)
}
