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
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type Post struct {
	Number int
	Body   string
}

type GitHub struct {
	t   testing.TB
	dir string
}

// script is one file for every test, because macOS checks each new program for about 150 ms before
// the program first starts.
func script(t testing.TB) string {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(source), "gh.sh")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// Install also sets GH_TOKEN, except in a test that already says what it is, because Tsune starts no gh
// without a token.
func Install(t testing.TB, login string) *GitHub {
	t.Helper()
	if _, said := os.LookupEnv("GH_TOKEN"); !said {
		t.Setenv("GH_TOKEN", "fixture")
	}
	bin := t.TempDir()
	dir := filepath.Join(bin, "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(script(t), filepath.Join(bin, "gh")); err != nil {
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

// SetStoredLogin signs the person in to the gh command. A call that has no GH_TOKEN then acts with this
// token, and Tokens shows an empty line for it.
func (g *GitHub) SetStoredLogin(token string) {
	g.t.Helper()
	g.writeText("stored-login", token+"\n")
}

func (g *GitHub) RemoveStoredLogin() {
	g.t.Helper()
	if err := os.Remove(filepath.Join(g.dir, "stored-login")); err != nil {
		g.t.Fatal(err)
	}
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
