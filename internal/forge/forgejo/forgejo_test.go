package forgejo

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
)

const token = "forgejo-bot-token"

var repo = forge.RepoRef{Host: "forgejo.test", Owner: "owner", Name: "app"}

func newServer(t *testing.T) (*fakeforgejo.Server, *fakeforgejo.Repo) {
	t.Helper()
	server := fakeforgejo.New(t, token, fakeforgejo.User{Login: "jidoka", Email: "jidoka@forgejo.test", FullName: "Jidoka"})
	return server, server.AddRepo("owner", "app")
}

func newForge(server *fakeforgejo.Server) *Forge {
	return New(Options{Host: "forgejo.test", APIURL: server.APIURL(), Token: token, Handle: "jidoka"})
}

func TestFindPRPrefersTheOpenPullRequestAndSkipsForks(t *testing.T) {
	server, app := newServer(t)
	host := newForge(server)
	if found, err := host.FindPR(t.Context(), repo, "jidoka/j_1"); err != nil || found != nil {
		t.Fatalf("FindPR with none = %+v, %v", found, err)
	}
	closed := server.AddPull(app, "jidoka/j_1", "main")
	open := server.AddPull(app, "jidoka/j_1", "main")
	fork := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() {
		closed.Closed, closed.ChangedAt = true, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		fork.Fork = true
	})
	found, err := host.FindPR(t.Context(), repo, "jidoka/j_1")
	if err != nil || found == nil || found.Number != open.Number || found.Closed || found.Merged || found.OpenedAt.IsZero() {
		t.Fatalf("FindPR = %+v, %v; want the open #%d", found, err, open.Number)
	}
	// Every lookup names the branch, so a Forgejo that filters by head
	// sends back only its pull requests.
	for _, call := range server.Calls() {
		if strings.HasPrefix(call, "GET /repos/owner/app/pulls?") && !strings.Contains(call, "head=jidoka%2Fj_1") {
			t.Errorf("call %q does not filter by head", call)
		}
	}
	server.Update(func() { open.Closed = true })
	found, err = host.FindPR(t.Context(), repo, "jidoka/j_1")
	if err != nil || found == nil || found.Number != open.Number || !found.Closed {
		t.Fatalf("FindPR with only closed ones = %+v, %v; want the newest, #%d", found, err, open.Number)
	}
}

// A Forgejo that ignores the head filter sends every pull request, page by
// page; FindPR still finds the branch's own.
func TestFindPRPagesThroughPullRequestsOfOtherBranches(t *testing.T) {
	server, app := newServer(t)
	mine := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() {
		mine.Merged, mine.MergeSHA, mine.MergedHead, mine.ChangedAt = true, "landed", "head", time.Now()
	})
	for range 120 {
		server.AddPull(app, "other", "main")
	}
	server.Update(func() {
		for _, pull := range app.Pulls[1:] {
			pull.Closed = true
		}
	})
	server.IgnoresHead = true
	found, err := newForge(server).FindPR(t.Context(), repo, "jidoka/j_1")
	if err != nil || found == nil || found.Number != mine.Number || !found.Merged || found.MergeSHA != "landed" || found.ChangedAt.IsZero() {
		t.Fatalf("FindPR = %+v, %v", found, err)
	}
}

func TestPullRequestMapsMergeability(t *testing.T) {
	for _, test := range []struct {
		name        string
		unmergeable bool
		mergeBase   string
		want        forge.MergeState
	}{
		{"clean and up to date", false, "base", forge.MergeReady},
		{"clean and behind", false, "older", forge.MergeBehind},
		// Only a branch behind its base can conflict with it, and updating
		// the branch says whether it does.
		{"unmergeable and behind", true, "older", forge.MergeBehind},
		// Forgejo has not finished checking, or the pull request is a draft.
		{"unmergeable and up to date", true, "base", forge.MergeUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, app := newServer(t)
			pull := server.AddPull(app, "jidoka/j_1", "main")
			server.Update(func() {
				pull.HeadSHA, pull.BaseSHA, pull.MergeBase, pull.Unmergeable = "head", "base", test.mergeBase, test.unmergeable
			})
			found, err := newForge(server).PullRequest(t.Context(), repo, pull.Number)
			if err != nil {
				t.Fatal(err)
			}
			want := forge.PullRequest{Number: pull.Number, URL: "https://forgejo.test/owner/app/pulls/1", State: forge.PROpen, MergeState: test.want, HeadSHA: "head"}
			if found != want {
				t.Fatalf("PullRequest = %+v, want %+v", found, want)
			}
		})
	}
}

func TestPullRequestReadsMergedAndClosedStates(t *testing.T) {
	server, app := newServer(t)
	merged := server.AddPull(app, "a", "main")
	closed := server.AddPull(app, "b", "main")
	server.Update(func() { merged.Merged, merged.MergedHead = true, "head"; closed.Closed = true })
	host := newForge(server)
	for pull, want := range map[*fakeforgejo.Pull]forge.PRState{merged: forge.PRMerged, closed: forge.PRClosed} {
		if found, err := host.PullRequest(t.Context(), repo, pull.Number); err != nil || found.State != want {
			t.Errorf("PullRequest(#%d) = %+v, %v; want %s", pull.Number, found, err, want)
		}
	}
}

func TestChecksReadTheHeadCommitsStatuses(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() {
		pull.HeadSHA = "head"
		app.Statuses["head"] = []fakeforgejo.Status{
			{Context: "ci / test", State: "pending", TargetURL: "https://forgejo.test/owner/app/actions/runs/1"},
			{Context: "ci / lint", State: "success"},
			{Context: "ci / build", State: "failure"},
			{Context: "ci / deploy", State: "error"},
			{Context: "ci / docs", State: "warning"},
			{Context: "ci / skipped", State: "skipped"},
		}
		app.Statuses[""] = []fakeforgejo.Status{{Context: "another commit's", State: "failure"}}
	})
	host := newForge(server)
	checks, err := host.Checks(t.Context(), repo, pull.Number)
	if err != nil {
		t.Fatal(err)
	}
	want := []forge.Check{
		{Name: "ci / test", State: forge.CheckPending, Link: "https://forgejo.test/owner/app/actions/runs/1"},
		{Name: "ci / lint", State: forge.CheckPass},
		{Name: "ci / build", State: forge.CheckFail},
		{Name: "ci / deploy", State: forge.CheckFail},
		{Name: "ci / docs", State: forge.CheckPass},
		{Name: "ci / skipped", State: forge.CheckSkipped},
	}
	if !slices.Equal(checks, want) {
		t.Fatalf("checks = %+v\nwant %+v", checks, want)
	}
	// The pending check passes on a later look.
	server.Update(func() { app.Statuses["head"] = []fakeforgejo.Status{{Context: "ci / test", State: "success"}} })
	if checks, err = host.Checks(t.Context(), repo, pull.Number); err != nil || !slices.Equal(checks, []forge.Check{{Name: "ci / test", State: forge.CheckPass}}) {
		t.Fatalf("checks = %+v, %v", checks, err)
	}
}

func TestChecksAreEmptyWhenTheCommitHasNone(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() { pull.HeadSHA = "head" })
	if checks, err := newForge(server).Checks(t.Context(), repo, pull.Number); err != nil || len(checks) != 0 {
		t.Fatalf("checks = %+v, %v", checks, err)
	}
}

func TestMergePinsTheHeadDeletesTheBranchAndUsesTheFirstAllowedStyle(t *testing.T) {
	for _, test := range []struct {
		allowed []string
		want    string
	}{
		{[]string{"merge", "squash"}, "merge"},
		{[]string{"squash", "rebase"}, "rebase"},
		{[]string{"squash", "rebase-merge"}, "rebase-merge"},
		{[]string{"fast-forward-only", "squash"}, "squash"},
		{[]string{"fast-forward-only"}, "fast-forward-only"},
	} {
		t.Run(test.want, func(t *testing.T) {
			server, app := newServer(t)
			pull := server.AddPull(app, "jidoka/j_1", "main")
			server.Update(func() { app.MergeStyles, pull.HeadSHA = test.allowed, "head" })
			sha, err := newForge(server).Merge(t.Context(), repo, pull.Number, "head")
			if err != nil || sha != "merge-head" {
				t.Fatalf("Merge = %q, %v", sha, err)
			}
			server.Read(func() {
				if !pull.Merged || pull.MergeStyle != test.want || pull.MergedHead != "head" {
					t.Fatalf("pull = %+v, want merged with %s", pull, test.want)
				}
			})
		})
	}
}

func TestMergeRefusals(t *testing.T) {
	for _, test := range []struct {
		name    string
		setup   func(*fakeforgejo.Repo, *fakeforgejo.Pull)
		head    string
		kind    forge.ErrorKind
		message string
	}{
		{"head moved", func(*fakeforgejo.Repo, *fakeforgejo.Pull) {}, "older", forge.Permanent, "head out of date"},
		{"conflict", func(_ *fakeforgejo.Repo, pull *fakeforgejo.Pull) { pull.Conflicts = true }, "head", forge.Conflict, "the branch conflicts with its base"},
		// Forgejo is still checking whether the branch merges.
		{"not mergeable yet", func(_ *fakeforgejo.Repo, pull *fakeforgejo.Pull) { pull.Unmergeable = true }, "head", forge.Transient, "Please try again later"},
		{"no style allowed", func(app *fakeforgejo.Repo, _ *fakeforgejo.Pull) { app.MergeStyles = nil }, "head", forge.Permanent, "owner/app allows no merge style Jidoka can use"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, app := newServer(t)
			pull := server.AddPull(app, "jidoka/j_1", "main")
			server.Update(func() { pull.HeadSHA = "head"; test.setup(app, pull) })
			_, err := newForge(server).Merge(t.Context(), repo, pull.Number, test.head)
			if forge.KindOf(err) != test.kind || err.Error() != test.message {
				t.Fatalf("err = %v (%s), want %q (%s)", err, forge.KindOf(err), test.message, test.kind)
			}
		})
	}
}

// Forgejo merges before it deletes the branch, and refuses the request when
// it cannot delete it. The merge stands.
func TestMergeStandsWhenTheBranchCannotBeDeleted(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() { pull.HeadSHA, pull.Merged, pull.MergedHead, pull.MergeSHA = "head", true, "head", "landed" })
	server.Fail("POST", "/repos/owner/app/pulls/1/merge", http.StatusForbidden, "insufficient permission to delete head branch", 1)
	if sha, err := newForge(server).Merge(t.Context(), repo, pull.Number, "head"); err != nil || sha != "landed" {
		t.Fatalf("Merge = %q, %v", sha, err)
	}
}

// Close closes the pull request and deletes its branch, and closing it again
// finds both done. A merged pull request and a fork's branch are left alone.
func TestCloseClosesThePullRequestAndDeletesItsBranchOnce(t *testing.T) {
	server, app := newServer(t)
	open := server.AddPull(app, "jidoka/j_1", "main")
	fork := server.AddPull(app, "feature", "main")
	merged := server.AddPull(app, "jidoka/j_2", "main")
	server.Update(func() { fork.Fork, merged.Merged = true, true })
	host := newForge(server)
	for range 2 {
		if err := host.Close(t.Context(), repo, open.Number); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := host.FindPR(t.Context(), repo, "jidoka/j_1"); err != nil || found == nil || !found.Closed || found.Merged {
		t.Fatalf("closed: %+v, %v", found, err)
	}
	for _, number := range []int{fork.Number, merged.Number} {
		if err := host.Close(t.Context(), repo, number); err != nil {
			t.Fatalf("Close(%d) = %v", number, err)
		}
	}
	server.Read(func() {
		if !fork.Closed || merged.Closed || !slices.Equal(app.DeletedBranches, []string{"jidoka/j_1"}) {
			t.Fatalf("fork closed = %t, merged closed = %t, deleted %q; want the fork closed and only jidoka/j_1 deleted", fork.Closed, merged.Closed, app.DeletedBranches)
		}
	})
	if closes := slices.DeleteFunc(server.Calls(), func(call string) bool { return call != "PATCH /repos/owner/app/pulls/1" }); len(closes) != 1 {
		t.Fatalf("closed pull request 1 %d times, want once", len(closes))
	}
}

func TestCloseFailsWhenTheBranchCannotBeDeleted(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	server.Fail("DELETE", "/repos/owner/app/branches/", http.StatusForbidden, "branch jidoka/j_1 is protected", 1)
	if err := newForge(server).Close(t.Context(), repo, pull.Number); !forge.IsPermanent(err) || err.Error() != "branch jidoka/j_1 is protected" {
		t.Fatalf("err = %v (%s), want Forgejo's refusal", err, forge.KindOf(err))
	}
}

// A branch update merges the base in, whatever style the repository updates
// branches with by default, so its head merges the old head with the base.
func TestUpdateBranchMergesTheBase(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	host := newForge(server)
	if err := host.UpdateBranch(t.Context(), repo, pull.Number); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(server.Calls(), "POST /repos/owner/app/pulls/1/update?style=merge") {
		t.Fatalf("calls = %q", server.Calls())
	}
	server.Update(func() { pull.Conflicts = true })
	if err := host.UpdateBranch(t.Context(), repo, pull.Number); !forge.IsConflict(err) || err.Error() != "merge failed because of conflict" {
		t.Fatalf("err = %v (%s)", err, forge.KindOf(err))
	}
}

// Parents and OnBase read the repository's commits: a merge of the base into
// the branch has the old head and the base's head as its parents, and only
// the base's commits are on the base.
func TestParentsAndOnBaseReadTheRepositorysCommits(t *testing.T) {
	server, app := newServer(t)
	remote := newRemote(t)
	work := t.TempDir()
	git(t, work, "clone", "--quiet", remote, ".")
	git(t, work, "commit", "--quiet", "--allow-empty", "-m", "the base moves")
	git(t, work, "push", "--quiet", "origin", "main")
	base := git(t, work, "rev-parse", "HEAD")
	git(t, work, "switch", "--quiet", "jidoka/j_1")
	old := git(t, work, "rev-parse", "HEAD")
	git(t, work, "merge", "--quiet", "--no-edit", "main")
	git(t, work, "push", "--quiet", "origin", "jidoka/j_1")
	merged := git(t, work, "rev-parse", "HEAD")
	server.Update(func() { app.Remote = remote })
	pull := server.AddPull(app, "jidoka/j_1", "main")
	host := newForge(server)

	if parents, err := host.Parents(t.Context(), repo, merged); err != nil || !slices.Equal(parents, []string{old, base}) {
		t.Fatalf("Parents = %q, %v; want %q", parents, err, []string{old, base})
	}
	if _, err := host.Parents(t.Context(), repo, strings.Repeat("0", 40)); !forge.IsNotFound(err) {
		t.Fatalf("Parents of a missing commit: err = %v", err)
	}
	for sha, want := range map[string]bool{base: true, old: false, merged: false} {
		if on, err := host.OnBase(t.Context(), repo, pull.Number, sha); err != nil || on != want {
			t.Fatalf("OnBase(%s) = %t, %v; want %t", sha, on, err, want)
		}
	}
}

func TestReviewsListSubmittedReviewsAndMarkTheBots(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	server.Update(func() {
		pull.Reviews = []fakeforgejo.Review{
			{Login: "alice", State: "APPROVED", SubmittedAt: at},
			{Login: "jidoka", State: "COMMENT", SubmittedAt: at.Add(time.Minute)},
			{Login: "bob", State: "PENDING"},
			{Login: "carol", State: "REQUEST_REVIEW"},
		}
	})
	reviews, err := newForge(server).Reviews(t.Context(), repo, pull.Number)
	if err != nil {
		t.Fatal(err)
	}
	want := []forge.Review{{Login: "alice", SubmittedAt: at}, {Login: "jidoka", Bot: true, SubmittedAt: at.Add(time.Minute)}}
	if !slices.Equal(reviews, want) {
		t.Fatalf("reviews = %+v, want %+v", reviews, want)
	}
}

func TestCommentsAndLabels(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() { app.Labels = []fakeforgejo.Label{{ID: 1, Name: "jidoka: merge-gate", Color: "0e8a16"}} })
	host := newForge(server)
	if err := host.Comment(t.Context(), repo, pull.Number, "Merged."); err != nil {
		t.Fatal(err)
	}
	if err := host.AddLabel(t.Context(), repo, pull.Number, "jidoka: merge-gate"); err != nil {
		t.Fatal(err)
	}
	server.Read(func() {
		if !slices.Equal(pull.Comments, []string{"Merged."}) || !slices.Equal(pull.Labels, []string{"jidoka: merge-gate"}) {
			t.Fatalf("pull = %+v", pull)
		}
	})
	if err := host.RemoveLabel(t.Context(), repo, pull.Number, "jidoka: merge-gate"); err != nil {
		t.Fatal(err)
	}
	server.Read(func() {
		if len(pull.Labels) != 0 {
			t.Fatalf("labels = %q", pull.Labels)
		}
	})
	if err := host.Comment(t.Context(), repo, 99, "Lost."); !forge.IsNotFound(err) {
		t.Fatalf("comment on a missing pull request = %v", err)
	}
}

func TestIssueTellsPullRequestsApart(t *testing.T) {
	server, app := newServer(t)
	server.Update(func() { app.Issues[5] = &fakeforgejo.Issue{Title: "Add a thing", Body: "Please."} })
	pull := server.AddPull(app, "jidoka/j_1", "main")
	host := newForge(server)
	if issue, err := host.Issue(t.Context(), repo, 5); err != nil || issue != (forge.Issue{Title: "Add a thing", Body: "Please."}) {
		t.Fatalf("Issue(5) = %+v, %v", issue, err)
	}
	if issue, err := host.Issue(t.Context(), repo, pull.Number); err != nil || !issue.IsPR {
		t.Fatalf("Issue(#%d) = %+v, %v", pull.Number, issue, err)
	}
	if _, err := host.Issue(t.Context(), repo, 99); !forge.IsNotFound(err) || !forge.IsPermanent(err) {
		t.Fatalf("missing issue = %v", err)
	}
}

func TestAccessReadsTheDefaultBranchProtectionAndAdmin(t *testing.T) {
	server, app := newServer(t)
	server.Update(func() { app.DefaultBranch, app.Protected, app.Admin = "trunk", true, true })
	access, err := newForge(server).Access(t.Context(), repo)
	if err != nil || access != (forge.Access{DefaultBranch: "trunk", Protected: true, Admin: true}) {
		t.Fatalf("Access = %+v, %v", access, err)
	}
	if _, err := newForge(server).Access(t.Context(), forge.RepoRef{Host: "forgejo.test", Owner: "owner", Name: "gone"}); !forge.IsNotFound(err) {
		t.Fatalf("Access on a missing repository = %v", err)
	}
}

func TestStepTokenIdentityAndEndpoint(t *testing.T) {
	server, _ := newServer(t)
	host := newForge(server)
	if got, err := host.StepToken(t.Context(), repo); err != nil || got != token {
		t.Fatalf("StepToken = %q, %v", got, err)
	}
	if identity, err := host.Identity(t.Context()); err != nil || identity != (forge.Identity{Name: "jidoka", Email: "jidoka@forgejo.test"}) {
		t.Fatalf("Identity = %+v, %v", identity, err)
	}
	if endpoint := host.Endpoint(); endpoint != (forge.Endpoint{Kind: forge.KindForgejo, APIURL: server.APIURL()}) {
		t.Fatalf("Endpoint = %+v", endpoint)
	}
	if url := host.PRURL(repo, 3); url != "https://forgejo.test/owner/app/pulls/3" {
		t.Fatalf("PRURL = %q", url)
	}
	if url := host.IssueURL(repo, 4); url != "https://forgejo.test/owner/app/issues/4" {
		t.Fatalf("IssueURL = %q", url)
	}
}

// Account finds a person by their login in any case. Once they rename their
// account, the old login finds nothing and AccountByID finds them under the
// new one.
func TestAccountByIDFollowsARename(t *testing.T) {
	server, _ := newServer(t)
	host := newForge(server)
	id := server.AddAccount("ana")
	want := forge.Account{ID: strconv.FormatInt(id, 10), Login: "ana"}
	if found, err := host.Account(t.Context(), "ANA"); err != nil || found != want {
		t.Fatalf("Account = %+v, %v; want %+v", found, err, want)
	}
	server.RenameAccount(id, "ana-b")
	if _, err := host.Account(t.Context(), "ana"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("Account of the old login = %v, want ErrNoAccount", err)
	}
	want.Login = "ana-b"
	if found, err := host.AccountByID(t.Context(), want.ID); err != nil || found != want {
		t.Fatalf("AccountByID = %+v, %v; want %+v", found, err, want)
	}
	if _, err := host.AccountByID(t.Context(), "12345"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("AccountByID of no account = %v, want ErrNoAccount", err)
	}
	asked := len(server.Calls())
	if _, err := host.Account(t.Context(), "../repos/owner/app"); !errors.Is(err, forge.ErrNoAccount) || len(server.Calls()) != asked {
		t.Fatalf("Account of a path = %v, want ErrNoAccount without asking Forgejo", err)
	}
	if !slices.Contains(server.Calls(), "GET /users/search?uid="+want.ID) {
		t.Fatalf("calls = %q, want a search by ID", server.Calls())
	}

	// A failure that is not Forgejo's answer keeps its kind, so a caller never
	// takes an outage for an account that is gone.
	server.Fail("GET", "/users/", http.StatusBadGateway, "", 2)
	if _, err := host.Account(t.Context(), "ana-b"); errors.Is(err, forge.ErrNoAccount) || !forge.IsTransient(err) {
		t.Fatalf("Account while Forgejo fails = %v (%s), want a transient failure", err, forge.KindOf(err))
	}
	if _, err := host.AccountByID(t.Context(), want.ID); errors.Is(err, forge.ErrNoAccount) || !forge.IsTransient(err) {
		t.Fatalf("AccountByID while Forgejo fails = %v (%s), want a transient failure", err, forge.KindOf(err))
	}
}

func TestIdentityRefusesATokenOfAnotherAccount(t *testing.T) {
	server, _ := newServer(t)
	host := New(Options{Host: "forgejo.test", APIURL: server.APIURL(), Token: token, Handle: "someone-else"})
	if _, err := host.Identity(t.Context()); err == nil || err.Error() != `the token for forgejo.test belongs to "jidoka", not the handle "someone-else"` {
		t.Fatalf("Identity = %v", err)
	}
}

// A user without an email address, or one who hides it, still commits with
// an address Forgejo links to the account.
func TestIdentityFallsBackToANoReplyAddress(t *testing.T) {
	server := fakeforgejo.New(t, token, fakeforgejo.User{Login: "jidoka"})
	identity, err := newForge(server).Identity(t.Context())
	if err != nil || identity != (forge.Identity{Name: "jidoka", Email: "jidoka@noreply.forgejo.test"}) {
		t.Fatalf("Identity = %+v, %v", identity, err)
	}
}

func TestFailuresHaveNeutralKinds(t *testing.T) {
	for _, test := range []struct {
		status  int
		message string
		check   func(error) bool
		text    string
	}{
		{http.StatusNotFound, "The target couldn't be found.", forge.IsNotFound, "The target couldn't be found."},
		{http.StatusTooManyRequests, "", forge.IsRateLimited, "Forgejo answered 429 Too Many Requests"},
		{http.StatusBadGateway, "", func(err error) bool { return forge.KindOf(err) == forge.Transient }, "Forgejo answered 502 Bad Gateway"},
		{http.StatusUnauthorized, "token is required", forge.IsPermanent, "token is required"},
		{http.StatusForbidden, "", forge.IsPermanent, "Forgejo answered 403 Forbidden"},
		{http.StatusUnprocessableEntity, "Title: Required", forge.IsPermanent, "Title: Required"},
	} {
		t.Run(http.StatusText(test.status), func(t *testing.T) {
			server, _ := newServer(t)
			server.Fail("GET", "/repos/owner/app", test.status, test.message, 1)
			_, err := newForge(server).Access(t.Context(), repo)
			if !test.check(err) || err.Error() != test.text {
				t.Fatalf("err = %v (%s)", err, forge.KindOf(err))
			}
		})
	}
}

func TestAnUnreachableForgeIsTransient(t *testing.T) {
	server, _ := newServer(t)
	server.Close()
	_, err := newForge(server).Access(t.Context(), repo)
	if forge.KindOf(err) != forge.Transient {
		t.Fatalf("err = %v (%s)", err, forge.KindOf(err))
	}
}

func TestEveryRequestSendsTheToken(t *testing.T) {
	server, _ := newServer(t)
	host := New(Options{Host: "forgejo.test", APIURL: server.APIURL(), Token: "wrong", Handle: "jidoka"})
	if _, err := host.Access(t.Context(), repo); !forge.IsPermanent(err) || err.Error() != "token is required" {
		t.Fatalf("err = %v", err)
	}
}

func TestPullDiffReadsThePullRequestsDiffWhole(t *testing.T) {
	server, app := newServer(t)
	host := newForge(server)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	want := "diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-a\n+b\n"
	server.Update(func() { pull.Diff = want })
	if got, err := host.PullDiff(t.Context(), repo, pull.Number); err != nil || got != want {
		t.Fatalf("PullDiff = %q, %v", got, err)
	}
	// A diff over the read limit is an error, never a truncated diff.
	server.Update(func() { pull.Diff = strings.Repeat("+x\n", maxResponseBytes/3+1) })
	if got, err := host.PullDiff(t.Context(), repo, pull.Number); err == nil {
		t.Fatalf("PullDiff of an oversized diff = %d bytes, nil error", len(got))
	}
}
