package github

import (
	"fmt"
	"hash/crc32"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

func TestContract(t *testing.T) {
	forgetest.Contract(t, func(t *testing.T) forgetest.Host {
		return &host{github: fakegh.Install(t, "jidoka")}
	})
}

type host struct {
	github   *fakegh.GitHub
	pulls    int
	accounts int64
	passed   []string
}

func (h *host) Forge() forge.Forge    { return New(nil) }
func (h *host) Step() forge.Step      { return NewStep("token") }
func (h *host) Repo() forge.RepoRef   { return repo }
func (h *host) SetRemote(path string) { h.github.SetRemote(path) }

func (h *host) AddPull(head string, state forge.PRState, fork bool) int {
	h.pulls++
	h.github.SetBranchPR(head, h.pulls, strings.ToUpper(string(state)), fork)
	return h.pulls
}

func (h *host) AddPullInto(head, base string, state forge.PRState) int {
	h.pulls++
	h.github.AddBranchPR(head, base, h.pulls, strings.ToUpper(string(state)))
	return h.pulls
}

func (h *host) Discuss(number int, reviews []forgetest.Review, comments []forge.ReviewComment) {
	link := func(anchor string, index int) string {
		return fmt.Sprintf("https://github.com/owner/repo/pull/%d#%s%d", number, anchor, index)
	}
	var submitted, onDiff, onPR []map[string]any
	for index, review := range reviews {
		found := map[string]any{"id": index + 1, "user": user(review.Login, review.Bot), "state": "PENDING", "body": review.Body, "html_url": link("pullrequestreview-", index)}
		// GitHub shows a draft and its comments to its author alone.
		if !review.Pending {
			found["state"], found["submitted_at"] = strings.ToUpper(string(review.State)), review.At
			for _, line := range review.Lines {
				// GitHub says null for a comment whose line left the diff.
				var on any
				if line.Line > 0 {
					on = line.Line
				}
				onDiff = append(onDiff, map[string]any{"id": len(onDiff) + 1, "pull_request_review_id": index + 1, "user": user(review.Login, review.Bot), "body": line.Body, "path": line.Path, "line": on, "html_url": link("discussion_r", len(onDiff)), "created_at": line.At})
			}
		}
		submitted = append(submitted, found)
	}
	for index, comment := range comments {
		onPR = append(onPR, map[string]any{"id": index + 1, "user": user(comment.Account.Login, comment.Account.Bot), "body": comment.Body, "html_url": link("issuecomment-", index), "created_at": comment.At})
	}
	h.github.SetReviews(number, submitted...)
	h.github.SetReviewComments(number, onDiff...)
	h.github.SetIssueComments(number, onPR...)
}

func (h *host) SetCommits(number int, commits ...forge.Commit) {
	var found []map[string]any
	for _, commit := range commits {
		found = append(found, map[string]any{
			"sha":      commit.SHA,
			"html_url": "https://github.com/owner/repo/commit/" + commit.SHA,
			"author":   user(commit.Login, commit.Bot),
			"commit":   map[string]any{"message": commit.Message, "committer": map[string]any{"date": commit.At}},
		})
	}
	h.github.SetCommits(number, found...)
}

// Land names the pull request on each commit that it brought in, as GitHub does.
func (h *host) Land(number int, landing forgetest.Landing) {
	for _, sha := range landing.Brought {
		h.github.SetCommitPRs(sha, fakegh.CommitPR{Repo: "owner/repo", Number: number, Merged: true})
	}
}

func user(login string, bot bool) any {
	if login == "" {
		return nil
	}
	kind := "User"
	if bot {
		kind = "Bot"
	}
	return map[string]any{"id": crc32.ChecksumIEEE([]byte(login)), "login": login, "type": kind}
}

func (h *host) FailCheck(_ int, log string) forge.Check {
	h.github.SetJob(99, log, map[string]any{"name": "Run tests", "conclusion": "failure"})
	return forge.Check{Name: "test", State: forge.CheckFail, Link: "https://github.com/owner/repo/actions/runs/5/job/99"}
}

func (h *host) PassCheck(_ int, name string) {
	h.passed = append(h.passed, name)
	var checks []map[string]string
	for _, passed := range h.passed {
		checks = append(checks, map[string]string{"name": passed, "bucket": "pass", "link": "https://ci.example.test/" + passed})
	}
	h.github.SetChecks(checks)
}

// RequireChecks puts the first name in the branch protection and the rest in
// a ruleset, so the case reads both.
func (h *host) RequireChecks(names ...string) {
	h.github.SetRequiredRules(names[:1], names[1:])
	var ran []map[string]string
	for _, name := range names {
		if slices.Contains(h.passed, name) {
			ran = append(ran, map[string]string{"name": name, "bucket": "pass", "link": "https://ci.example.test/" + name})
		}
	}
	h.github.SetRequiredChecks(ran)
}

func (h *host) Reran() []string {
	var links []string
	for _, write := range h.github.Writes() {
		var job string
		if _, err := fmt.Sscanf(write, "POST repos/owner/repo/actions/jobs/%s", &job); err == nil {
			if id, found := strings.CutSuffix(job, "/rerun"); found {
				links = append(links, "https://github.com/owner/repo/actions/runs/5/job/"+id)
			}
		}
	}
	return links
}

func (h *host) AddAccount(login string) string {
	h.accounts++
	id := 583230 + h.accounts
	h.github.SetAccount(id, login)
	return strconv.FormatInt(id, 10)
}

func (h *host) RenameAccount(id, login string) {
	parsed, _ := strconv.ParseInt(id, 10, 64)
	h.github.SetAccount(parsed, login)
}

func (h *host) SetPermission(id string, permission forge.Permission) {
	parsed, _ := strconv.ParseInt(id, 10, 64)
	h.github.SetPermission(parsed, string(permission))
}

func (h *host) RefuseBranchDeletion(refusal string) {
	h.github.FailOn("git/refs/heads", "gh: "+refusal+" (HTTP 403)")
}

func (h *host) FailMerge(number int, lands bool) {
	h.github.FailMerge(number, "gh: Bad Gateway (HTTP 502)", lands)
}

func (h *host) FailLookups() { h.github.Fail("gh: Bad Gateway (HTTP 502)") }

func (h *host) Closed() (closed []int) {
	for _, number := range h.github.Closed() {
		parsed, _ := strconv.Atoi(number)
		closed = append(closed, parsed)
	}
	return closed
}

func (h *host) DeletedBranches() []string { return h.github.DeletedBranches() }

func (h *host) Pull(number int) forge.PRChange {
	base := h.github.PRBase(number)
	if base == "" {
		base = "main"
	}
	return forge.PRChange{Base: base, Title: h.github.PRTitle(number), Body: h.github.PRBody(number)}
}

func (h *host) Comments(number int) (bodies []string) {
	for _, post := range h.github.Posted() {
		if post.Number == number {
			bodies = append(bodies, post.Body)
		}
	}
	return bodies
}

func (h *host) Labels(number int) []string { return h.github.Labels(number) }

func (h *host) Assignees(number int) []string { return h.github.Assignees(number) }

func (h *host) RefuseAssignees() { h.github.RefuseAssignees() }

func (h *host) NoReply(id, login string) string {
	return id + "+" + login + "@users.noreply.github.com"
}

func (h *host) RepoLabels() (labels []forge.Label) {
	for _, label := range h.github.RepoLabels() {
		labels = append(labels, forge.Label(label))
	}
	return labels
}
