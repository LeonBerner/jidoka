package forgejo

import (
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

// The fake holds at most two items to a page, so every list a case reads
// takes more than one.
func TestContract(t *testing.T) {
	forgetest.Contract(t, func(t *testing.T) forgetest.Host {
		server, app := newServer(t)
		server.MaxResponseItems = 2
		app.Private, app.Collaborators = true, map[int64]string{}
		return &host{server: server, app: app}
	})
}

type host struct {
	server *fakeforgejo.Server
	app    *fakeforgejo.Repo
}

func (h *host) Forge() forge.Forge    { return newForge(h.server) }
func (h *host) Step() forge.Step      { return NewStep(h.server.APIURL(), token, http.DefaultTransport) }
func (h *host) Repo() forge.RepoRef   { return repo }
func (h *host) SetRemote(path string) { h.server.Update(func() { h.app.Remote = path }) }

func (h *host) AddPull(head string, state forge.PRState, fork bool) int {
	pull := h.server.AddPull(h.app, head, "main")
	h.server.Update(func() { pull.Fork, pull.Closed, pull.Merged = fork, state == forge.PRClosed, state == forge.PRMerged })
	return pull.Number
}

func (h *host) AddPullInto(head, base string, state forge.PRState) int {
	pull := h.server.AddPull(h.app, head, base)
	h.server.Update(func() { pull.Closed, pull.Merged = state == forge.PRClosed, state == forge.PRMerged })
	return pull.Number
}

// Call pull inside Update or Read.
func (h *host) pull(number int) *fakeforgejo.Pull {
	return h.app.Pulls[slices.IndexFunc(h.app.Pulls, func(pull *fakeforgejo.Pull) bool { return pull.Number == number })]
}

func (h *host) Discuss(number int, reviews []forgetest.Review, comments []forge.ReviewComment) {
	h.server.Update(func() {
		pull := h.pull(number)
		for _, review := range reviews {
			state := map[forge.ReviewState]string{forge.ReviewApproved: "APPROVED", forge.ReviewChangesRequested: "REQUEST_CHANGES", forge.ReviewCommented: "COMMENT"}[review.State]
			if review.Pending {
				state = "PENDING"
			}
			var lines []fakeforgejo.LineComment
			for _, line := range review.Lines {
				lines = append(lines, fakeforgejo.LineComment{Path: line.Path, Line: line.Line, Body: line.Body, CreatedAt: line.At})
			}
			pull.Reviews = append(pull.Reviews, fakeforgejo.Review{Login: review.Login, State: state, Body: review.Body, Comments: lines, SubmittedAt: review.At})
		}
		for index, comment := range comments {
			pull.Discussion = append(pull.Discussion, fakeforgejo.Comment{ID: int64(index + 1), Login: comment.Account.Login, Body: comment.Body, CreatedAt: comment.At})
		}
	})
}

func (h *host) SetCommits(number int, commits ...forge.Commit) {
	h.server.Update(func() {
		pull := h.pull(number)
		for _, commit := range commits {
			pull.Commits = append(pull.Commits, fakeforgejo.Commit{SHA: commit.SHA, Login: commit.Login, Message: commit.Message, Committed: commit.At})
		}
	})
}

func (h *host) Land(number int, landing forgetest.Landing) {
	h.server.Update(func() {
		pull := h.pull(number)
		pull.Merged, pull.MergeSHA, pull.HeadSHA, pull.MergeBase = true, landing.MergeSHA, landing.Head, landing.MergeBase
	})
}

func (h *host) FailCheck(number int, log string) forge.Check {
	const link = "/owner/app/actions/runs/3/jobs/0"
	h.server.Update(func() {
		h.pull(number).HeadSHA = "head"
		h.app.Statuses["head"] = []fakeforgejo.Status{{Context: "ci / test", State: "failure", TargetURL: link, Description: "Failing after 1m"}}
		h.app.Runs = []fakeforgejo.Run{{ID: 41, Number: 3, Jobs: []fakeforgejo.Job{{ID: 77, Log: log}}}}
	})
	return forge.Check{Name: "ci / test", State: forge.CheckFail, Link: link}
}

func (h *host) PassCheck(number int, name string) {
	h.server.Update(func() {
		h.pull(number).HeadSHA = "head"
		h.app.Statuses["head"] = append(h.app.Statuses["head"], fakeforgejo.Status{Context: name, State: "success"})
	})
}

func (h *host) RequireChecks(names ...string) {
	h.server.Update(func() { h.app.RequiredChecks = names })
}

func (h *host) Reran() []string { return nil }

func (h *host) AddAccount(login string) string {
	return strconv.FormatInt(h.server.AddAccount(login), 10)
}

func (h *host) RenameAccount(id, login string) {
	parsed, _ := strconv.ParseInt(id, 10, 64)
	h.server.RenameAccount(parsed, login)
}

func (h *host) SetPermission(id string, permission forge.Permission) {
	parsed, _ := strconv.ParseInt(id, 10, 64)
	h.server.Update(func() { h.app.Collaborators[parsed] = string(permission) })
}

func (h *host) RefuseBranchDeletion(refusal string) {
	h.server.Fail(http.MethodDelete, "/repos/owner/app/branches/", http.StatusForbidden, refusal, 1)
}

func (h *host) FailMerge(number int, lands bool) {
	if lands {
		h.server.Update(func() { h.pull(number).LoseMergeAnswer = true })
		return
	}
	h.server.Fail(http.MethodPost, "/repos/owner/app/pulls/"+strconv.Itoa(number)+"/merge", http.StatusBadGateway, "", 1)
}

func (h *host) FailLookups() {
	h.server.Fail(http.MethodGet, "/", http.StatusBadGateway, "", math.MaxInt)
}

// Closed counts every request that edits a pull request, as closing one does. The
// cases that read it edit nothing else.
func (h *host) Closed() (closed []int) {
	for _, call := range h.server.Calls() {
		if number, ok := strings.CutPrefix(call, "PATCH /repos/owner/app/pulls/"); ok {
			parsed, _ := strconv.Atoi(number)
			closed = append(closed, parsed)
		}
	}
	return closed
}

func (h *host) DeletedBranches() (deleted []string) {
	h.server.Read(func() { deleted = append(deleted, h.app.DeletedBranches...) })
	return deleted
}

func (h *host) Pull(number int) (change forge.PRChange) {
	h.server.Read(func() {
		pull := h.pull(number)
		change = forge.PRChange{Base: pull.Base, Title: pull.Title, Body: pull.Body}
	})
	return change
}

func (h *host) Comments(number int) (comments []string) {
	h.server.Read(func() { comments = append(comments, h.pull(number).Comments...) })
	return comments
}

func (h *host) Labels(number int) (labels []string) {
	h.server.Read(func() { labels = append(labels, h.pull(number).Labels...) })
	return labels
}

func (h *host) Assignees(number int) (logins []string) {
	h.server.Read(func() { logins = append(logins, h.pull(number).Assignees...) })
	return logins
}

func (h *host) RefuseAssignees() { h.server.Update(func() { h.app.CannotAssign = true }) }

func (h *host) NoReply(_, login string) string {
	return strings.ToLower(login) + "@" + fakeforgejo.NoReplyDomain
}

func (h *host) RepoLabels() (labels []forge.Label) {
	h.server.Read(func() {
		for _, label := range h.app.Labels {
			labels = append(labels, forge.Label{Name: label.Name, Color: label.Color, Description: label.Description})
		}
	})
	return labels
}
