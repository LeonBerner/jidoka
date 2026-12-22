package forgejo

import (
	"errors"
	"fmt"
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
	if found, err := host.FindPR(t.Context(), repo, "jidoka/j_1", ""); err != nil || found != nil {
		t.Fatalf("FindPR with none = %+v, %v", found, err)
	}
	closed := server.AddPull(app, "jidoka/j_1", "main")
	open := server.AddPull(app, "jidoka/j_1", "main")
	fork := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() {
		closed.Closed, closed.ChangedAt = true, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		fork.Fork = true
	})
	found, err := host.FindPR(t.Context(), repo, "jidoka/j_1", "")
	if err != nil || found == nil || found.Number != open.Number || found.Closed || found.Merged || found.OpenedAt.IsZero() {
		t.Fatalf("FindPR = %+v, %v; want the open #%d", found, err, open.Number)
	}
	for _, call := range server.Calls() {
		if strings.HasPrefix(call, "GET /repos/owner/app/pulls?") && !strings.Contains(call, "head=jidoka%2Fj_1") {
			t.Errorf("call %q does not filter by head", call)
		}
	}
	server.Update(func() { open.Closed = true })
	found, err = host.FindPR(t.Context(), repo, "jidoka/j_1", "")
	if err != nil || found == nil || found.Number != open.Number || !found.Closed {
		t.Fatalf("FindPR with only closed ones = %+v, %v; want the newest, #%d", found, err, open.Number)
	}
}

func TestFindPRPagesThroughPullRequestsOfOtherBranches(t *testing.T) {
	server, app := newServer(t)
	mine := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() {
		mine.Merged, mine.MergeSHA, mine.MergedHead, mine.ChangedAt = true, "landed", "head", time.Now()
		mine.UpdatedAt = mine.ChangedAt.Add(time.Minute)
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
	found, err := newForge(server).FindPR(t.Context(), repo, "jidoka/j_1", "")
	if err != nil || found == nil || found.Number != mine.Number || !found.Merged || found.MergeSHA != "landed" || found.ChangedAt.IsZero() || !found.UpdatedAt.Equal(mine.UpdatedAt) {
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
		{"unmergeable and behind", true, "older", forge.MergeBehind},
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
			merged, err := newForge(server).Merge(t.Context(), repo, pull.Number, "head")
			if err != nil || merged != (forge.MergeResult{MergeSHA: "merge-head"}) {
				t.Fatalf("Merge = %+v, %v", merged, err)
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

func TestMergeStandsWhenTheBranchCannotBeDeleted(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	server.Update(func() { pull.HeadSHA, pull.Merged, pull.MergedHead, pull.MergeSHA = "head", true, "head", "landed" })
	server.Fail("POST", "/repos/owner/app/pulls/1/merge", http.StatusForbidden, "insufficient permission to delete head branch", 1)
	if merged, err := newForge(server).Merge(t.Context(), repo, pull.Number, "head"); err != nil || merged != (forge.MergeResult{MergeSHA: "landed"}) {
		t.Fatalf("Merge = %+v, %v", merged, err)
	}
}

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

func TestReviewCommentsReadForgejosReviewsAsTheyWerePosted(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	at := func(minute int) time.Time { return time.Date(2026, 11, 20, 10, minute, 0, 0, time.UTC) }
	server.Update(func() {
		pull.Reviews = []fakeforgejo.Review{
			{Login: "alice", State: "REQUEST_CHANGES", Body: "Two things.", SubmittedAt: at(0), UpdatedAt: at(9), Comments: []fakeforgejo.LineComment{
				{Path: "main.go", Line: 4, Body: "Rename it.", CreatedAt: at(1)},
				{Path: "main.go", OldLine: 7, Body: "Keep this.", CreatedAt: at(2)},
				{Path: "main.go", Line: 4, Login: "bob", Body: "Agreed.", CreatedAt: at(12)},
			}},
			{Login: "carol", State: "REQUEST_CHANGES", Dismissed: true, Body: "No longer.", SubmittedAt: at(20)},
		}
		pull.Discussion = []fakeforgejo.Comment{{ID: 1, Login: "forgejo-actions", Body: "Backport?", CreatedAt: at(30)}}
	})
	comments, err := newForge(server).ReviewComments(t.Context(), repo, pull.Number)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, each := range comments {
		got = append(got, fmt.Sprintf("%s %s %s line %d posted :%02d: %s", each.Account.Login, each.Kind, each.Review, each.Line, each.PostedAt.UTC().Minute(), each.Body))
	}
	want := []string{
		"alice review changes_requested line 0 posted :09: Two things.",
		"alice diff changes_requested line 4 posted :09: Rename it.",
		"alice diff changes_requested line 7 posted :09: Keep this.",
		"bob diff changes_requested line 4 posted :12: Agreed.",
		"carol review commented line 0 posted :20: No longer.",
		"forgejo-actions conversation  line 0 posted :30: Backport?",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("comments = %q\nwant %q", got, want)
	}
	if own := comments[len(comments)-1].Account; own != (forge.Account{Login: "forgejo-actions", Bot: true}) {
		t.Fatalf("Forgejo's own account = %+v, want a bot with no ID", own)
	}
}

func TestIssueTellsPullRequestsApartAndAMissingOneIsNotFound(t *testing.T) {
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
	if err := host.Comment(t.Context(), repo, 99, "Lost."); !forge.IsNotFound(err) {
		t.Fatalf("comment on a missing pull request = %v", err)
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
	if got, err := host.StepToken(t.Context(), repo, forge.ScopeJob); err != nil || got != token {
		t.Fatalf("StepToken = %q, %v", got, err)
	}
	if got, err := host.StepToken(t.Context(), repo, forge.ScopeRead); got != "" || !errors.Is(err, forge.ErrNoStepToken) {
		t.Fatalf("StepToken(ScopeRead) = %q, %v; want ErrNoStepToken", got, err)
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

func TestIdentityRefusesATokenOfAnotherAccount(t *testing.T) {
	server, _ := newServer(t)
	host := New(Options{Host: "forgejo.test", APIURL: server.APIURL(), Token: token, Handle: "someone-else"})
	if _, err := host.Identity(t.Context()); err == nil || err.Error() != `the token for forgejo.test belongs to "jidoka", not the handle "someone-else"` {
		t.Fatalf("Identity = %v", err)
	}
}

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
		{http.StatusTooManyRequests, "", func(err error) bool { return forge.KindOf(err) == forge.RateLimited }, "Forgejo answered 429 Too Many Requests"},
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
	server.Update(func() { pull.Diff = strings.Repeat("+x\n", maxResponseBytes/3+1) })
	if got, err := host.PullDiff(t.Context(), repo, pull.Number); err == nil {
		t.Fatalf("PullDiff of an oversized diff = %d bytes, nil error", len(got))
	}
}

func TestUnmetRulesLeaveOutTheStartersOwnApproval(t *testing.T) {
	starter := forge.Account{ID: strconv.FormatInt(fakeforgejo.UserID("ana"), 10), Login: "ana"}
	approved := func(login string) fakeforgejo.Review { return fakeforgejo.Review{Login: login, State: "APPROVED"} }
	stale, dismissed, unofficial := approved("ben"), approved("ben"), approved("ben")
	stale.Stale, dismissed.Dismissed, unofficial.Unofficial = true, true, true
	own := []string{forge.OwnApproval}
	for _, test := range []struct {
		name     string
		starter  forge.Account
		required int
		reviews  []fakeforgejo.Review
		want     []string
	}{
		{"only the starter", starter, 1, []fakeforgejo.Review{approved("ana")}, own},
		{"another too", starter, 1, []fakeforgejo.Review{approved("ana"), approved("ben")}, nil},
		{"another twice", starter, 2, []fakeforgejo.Review{approved("ana"), approved("ben"), approved("ben")}, own},
		{"a stale one", starter, 1, []fakeforgejo.Review{approved("ana"), stale}, own},
		{"a dismissed one", starter, 1, []fakeforgejo.Review{approved("ana"), dismissed}, own},
		{"one that does not count", starter, 1, []fakeforgejo.Review{approved("ana"), unofficial}, own},
		{"none by the starter", starter, 1, []fakeforgejo.Review{stale}, nil},
		{"none required", starter, 0, []fakeforgejo.Review{approved("ana")}, nil},
		{"no starter", forge.Account{}, 1, []fakeforgejo.Review{approved("ana")}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, app := newServer(t)
			pull := server.AddPull(app, "jidoka/j_1", "main")
			app.RequiredApprovals, pull.Reviews = test.required, test.reviews
			if got, err := newForge(server).UnmetRules(t.Context(), repo, pull.Number, test.starter); err != nil || !slices.Equal(got, test.want) {
				t.Fatalf("unmet = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}

func TestCreditOnAServerThatAsksEveryoneToSignIn(t *testing.T) {
	server, _ := newServer(t)
	id := server.AddAccount("Ana")
	server.SignInRequired = true
	got, err := newForge(server).Credit(t.Context(), repo, forge.Account{ID: strconv.FormatInt(id, 10)})
	if want := (forge.Identity{Name: "Ana", Email: "ana@noreply." + repo.Host}); err != nil || got != want {
		t.Fatalf("Credit = %+v, %v; want %+v", got, err, want)
	}
}

// Forgejo reads status_check_contexts as globs, and needs each to match a
// status of the head.
func TestUnmetRulesNameARequiredContextWithNoStatus(t *testing.T) {
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	pull.HeadSHA = "head"
	app.Statuses["head"] = []fakeforgejo.Status{{Context: "lint / unit", State: "success"}, {Context: "ci / test", State: "failure"}}
	app.RequiredChecks = []string{"build", "lint*", "ci / *", "deploy/{eu,us}"}
	app.RequiredApprovals = 1
	pull.Reviews = []fakeforgejo.Review{{Login: "ana", State: "APPROVED"}}
	starter := forge.Account{ID: strconv.FormatInt(fakeforgejo.UserID("ana"), 10), Login: "ana"}
	want := []string{forge.NotRunRule("build"), forge.NotRunRule("deploy/{eu,us}"), forge.OwnApproval}
	if got, err := newForge(server).UnmetRules(t.Context(), repo, pull.Number, starter); err != nil || !slices.Equal(got, want) {
		t.Fatalf("unmet = %q, %v; want %q", got, err, want)
	}
	want = want[:2]
	if got, err := newForge(server).UnmetRules(t.Context(), repo, pull.Number, forge.Account{}); err != nil || !slices.Equal(got, want) {
		t.Fatalf("unmet with no starter = %q, %v; want %q", got, err, want)
	}
}
