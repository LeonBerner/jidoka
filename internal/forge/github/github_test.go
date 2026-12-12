package github

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/github/internal/ghclient"
)

var repo = forge.RepoRef{Host: forge.GitHubHost, Owner: "owner", Name: "repo"}

func TestMergeStateMapsEveryMergeStateStatus(t *testing.T) {
	for status, want := range map[string]forge.MergeState{
		"CLEAN":     forge.MergeReady,
		"HAS_HOOKS": forge.MergeReady,
		"UNSTABLE":  forge.MergeReady,
		"BEHIND":    forge.MergeBehind,
		"DIRTY":     forge.MergeConflicting,
		"UNKNOWN":   forge.MergeUnknown,
		"BLOCKED":   forge.MergeBlocked,
		"DRAFT":     forge.MergeBlocked,
		"":          forge.MergeBlocked,
		"NEW_VALUE": forge.MergeBlocked,
	} {
		if got := mergeState(status); got != want {
			t.Errorf("mergeState(%q) = %q, want %q", status, got, want)
		}
	}
}

func TestCheckStateMapsEveryBucket(t *testing.T) {
	for bucket, want := range map[string]forge.CheckState{
		"pass":     forge.CheckPass,
		"fail":     forge.CheckFail,
		"pending":  forge.CheckPending,
		"skipping": forge.CheckSkipped,
		"cancel":   forge.CheckCancelled,
		"":         forge.CheckSkipped,
	} {
		if got := checkState(bucket); got != want {
			t.Errorf("checkState(%q) = %q, want %q", bucket, got, want)
		}
	}
}

func TestPRStateMapsEveryState(t *testing.T) {
	for state, want := range map[string]forge.PRState{
		"OPEN":   forge.PROpen,
		"CLOSED": forge.PRClosed,
		"MERGED": forge.PRMerged,
	} {
		if got := prState(state); got != want {
			t.Errorf("prState(%q) = %q, want %q", state, got, want)
		}
	}
}

func TestClassifyGivesEveryGHFailureANeutralKind(t *testing.T) {
	for name, test := range map[string]struct {
		err  error
		kind forge.ErrorKind
	}{
		"429":            {&ghclient.Error{Kind: ghclient.ErrorRateLimit, Detail: "gh: Too Many Requests (HTTP 429)"}, forge.RateLimited},
		"403 rate limit": {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: API rate limit exceeded (HTTP 403)"}, forge.RateLimited},
		"404":            {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: Not Found (HTTP 404)"}, forge.NotFound},
		"timeout":        {&ghclient.Error{Kind: ghclient.ErrorTimeout, Detail: "signal: killed"}, forge.Transient},
		"401":            {&ghclient.Error{Kind: ghclient.ErrorAuth, Detail: "gh: Bad credentials (HTTP 401)"}, forge.Transient},
		"408":            {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: Request Timeout (HTTP 408)"}, forge.Transient},
		"502":            {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: Bad Gateway (HTTP 502)"}, forge.Transient},
		"network":        {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "error connecting to api.github.com"}, forge.Transient},
		"400":            {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: Bad Request (HTTP 400)"}, forge.Permanent},
		"403":            {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: Issue is locked (HTTP 403)"}, forge.Permanent},
		"410":            {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: Gone (HTTP 410)"}, forge.Permanent},
		"422":            {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "gh: Validation Failed (HTTP 422)"}, forge.Permanent},
		"no status":      {&ghclient.Error{Kind: ghclient.ErrorCommand, Detail: "something odd"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := classify(test.err)
			if kind := forge.KindOf(got); kind != test.kind {
				t.Fatalf("kind = %q, want %q", kind, test.kind)
			}
			if got.Error() != test.err.Error() {
				t.Fatalf("message = %q, want %q", got.Error(), test.err.Error())
			}
			if !errors.Is(got, test.err) {
				t.Fatal("classified error does not wrap the gh error")
			}
		})
	}
	if classify(nil) != nil {
		t.Fatal("classify(nil) is not nil")
	}
}

func TestRefusalKeepsTransientErrorsAndReadsAsGitHubsAnswer(t *testing.T) {
	if got := refusal(nil); got != nil {
		t.Fatalf("refusal(nil) = %v", got)
	}
	timeout := &ghclient.Error{Kind: ghclient.ErrorTimeout, Operation: "merge pull request", Detail: "signal: killed"}
	if got := refusal(timeout); !forge.IsTransient(got) || !errors.Is(got, timeout) {
		t.Fatalf("timeout = %T (%v), want a transient error wrapping it", got, got)
	}
	rateLimit := &ghclient.Error{Kind: ghclient.ErrorRateLimit, Operation: "merge pull request", Detail: "API rate limit exceeded (HTTP 403)"}
	if got := refusal(rateLimit); !forge.IsTransient(got) || !forge.IsRateLimited(got) {
		t.Fatalf("rate limit = %T (%v), want a transient rate limit", got, got)
	}
	refused := &ghclient.Error{Kind: ghclient.ErrorCommand, Operation: "merge pull request", Detail: "Required review is missing"}
	if got := refusal(refused); forge.IsTransient(got) || got.Error() != "Required review is missing" {
		t.Fatalf("refusal = %T (%q), want GitHub's message alone", got, got)
	}
	conflict := &ghclient.Error{Kind: ghclient.ErrorCommand, Operation: "update branch", Detail: "merge conflict between base and head (HTTP 422)"}
	if got := refusal(conflict); !forge.IsConflict(got) || got.Error() != "merge conflict between base and head (HTTP 422)" {
		t.Fatalf("conflict = %v (kind %q), want a conflict with GitHub's message", got, forge.KindOf(got))
	}
}

func TestFindPRReadsMergedAndClosedPullRequests(t *testing.T) {
	github := fakegh.Install(t, "bot")
	f := New(nil)
	if found, err := f.FindPR(t.Context(), repo, "jidoka/j_1"); err != nil || found != nil {
		t.Fatalf("no PR: %+v, %v", found, err)
	}
	github.SetBranchPRs("jidoka/j_1", []map[string]any{
		{"number": 4, "state": "MERGED", "isCrossRepository": false, "mergedAt": "2026-11-20T10:30:00Z", "createdAt": "2026-11-20T09:00:00Z", "mergeCommit": map[string]any{"oid": "deadbeef"}},
	})
	found, err := f.FindPR(t.Context(), repo, "jidoka/j_1")
	if err != nil || found == nil || !found.Merged || found.Closed || found.MergeSHA != "deadbeef" || found.ChangedAt.IsZero() || found.OpenedAt.IsZero() {
		t.Fatalf("merged: %+v, %v", found, err)
	}
	github.SetBranchPRs("jidoka/j_1", []map[string]any{
		{"number": 5, "state": "CLOSED", "isCrossRepository": false, "closedAt": "2026-11-20T10:30:00Z"},
	})
	found, err = f.FindPR(t.Context(), repo, "jidoka/j_1")
	if err != nil || found == nil || !found.Closed || found.Merged || found.ChangedAt.IsZero() {
		t.Fatalf("closed: %+v, %v", found, err)
	}
}

// Close closes the pull request and deletes its branch, and closing it again
// finds both done. A merged pull request and a fork's branch are left alone.
func TestCloseClosesThePullRequestAndDeletesItsBranchOnce(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetBranchPR("jidoka/j_1", 7, "OPEN", false)
	github.SetBranchPR("feature", 8, "OPEN", true)
	github.SetBranchPR("jidoka/j_2", 9, "MERGED", false)
	f := New(nil)
	for _, number := range []int{7, 7, 8, 9} {
		if err := f.Close(t.Context(), repo, number); err != nil {
			t.Fatalf("Close(%d) = %v", number, err)
		}
	}
	if found, err := f.FindPR(t.Context(), repo, "jidoka/j_1"); err != nil || found == nil || !found.Closed || found.Merged {
		t.Fatalf("closed: %+v, %v", found, err)
	}
	if closed, deleted := github.Closed(), github.DeletedBranches(); !slices.Equal(closed, []string{"7", "8"}) || !slices.Equal(deleted, []string{"jidoka/j_1"}) {
		t.Fatalf("closed %q and deleted %q, want 7 and the fork's 8 closed once and only jidoka/j_1 deleted", closed, deleted)
	}
}

func TestCloseFailsWhenTheBranchCannotBeDeleted(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetBranchPR("jidoka/j_1", 7, "OPEN", false)
	github.FailOn("git/refs/heads", "gh: Resource not accessible by integration (HTTP 403)")
	if err := New(nil).Close(t.Context(), repo, 7); !forge.IsPermanent(err) {
		t.Fatalf("err = %v (%s), want a permanent failure", err, forge.KindOf(err))
	}
}

func TestPullRequestAndChecksAreNeutral(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetBranchPR("jidoka/j_1", 7, "OPEN", false)
	github.SetChecks([]map[string]string{{"name": "lint", "bucket": "fail", "link": "https://ci.example.test/2"}})
	f := New(nil)
	pr, err := f.PullRequest(t.Context(), repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	if pr != (forge.PullRequest{Number: 7, URL: "https://github.com/owner/repo/pull/7", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "fakehead"}) {
		t.Fatalf("pull request = %+v", pr)
	}
	checks, err := f.Checks(t.Context(), repo, 7)
	if err != nil || len(checks) != 1 || checks[0] != (forge.Check{Name: "lint", State: forge.CheckFail, Link: "https://ci.example.test/2"}) {
		t.Fatalf("checks = %+v, %v", checks, err)
	}
}

func TestIssueCommentAndLabels(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetIssue(3, "Fix it", "Please")
	f := New(nil)
	issue, err := f.Issue(t.Context(), repo, 3)
	if err != nil || issue != (forge.Issue{Title: "Fix it", Body: "Please"}) {
		t.Fatalf("issue = %+v, %v", issue, err)
	}
	github.RemoveIssue(4)
	if _, err := f.Issue(t.Context(), repo, 4); !forge.IsNotFound(err) {
		t.Fatalf("missing issue: %v, want not found", err)
	}
	if err := f.Comment(t.Context(), repo, 3, "hello"); err != nil {
		t.Fatal(err)
	}
	if posted := github.Posted(); len(posted) != 1 || posted[0] != (fakegh.Post{Number: 3, Body: "hello"}) {
		t.Fatalf("posted = %+v", posted)
	}
	if err := f.AddLabel(t.Context(), repo, 3, "jidoka: in progress"); err != nil {
		t.Fatal(err)
	}
	if err := f.RemoveLabel(t.Context(), repo, 3, "jidoka: in progress"); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(github.Calls(), "\n")
	for _, want := range []string{"--method POST repos/owner/repo/issues/3/labels", "--method DELETE repos/owner/repo/issues/3/labels/jidoka:%20in%20progress"} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls missing %q:\n%s", want, calls)
		}
	}
}

// Account finds an account by its login in any case. Once its owner renames
// it, the old login finds nothing and AccountByID finds it under the new one.
func TestAccountByIDFollowsARename(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetAccount(583231, "octocat")
	f := New(nil)
	found, err := f.Account(t.Context(), "OctoCat")
	if err != nil || found != (forge.Account{ID: "583231", Login: "octocat"}) {
		t.Fatalf("Account = %+v, %v", found, err)
	}
	github.SetAccount(583231, "octo-renamed")
	if _, err := f.Account(t.Context(), "octocat"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("Account of the old login = %v, want ErrNoAccount", err)
	}
	found, err = f.AccountByID(t.Context(), "583231")
	if err != nil || found != (forge.Account{ID: "583231", Login: "octo-renamed"}) {
		t.Fatalf("AccountByID = %+v, %v", found, err)
	}
	if _, err := f.AccountByID(t.Context(), "999"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("AccountByID of no account = %v, want ErrNoAccount", err)
	}
	asked := len(github.Calls())
	if _, err := f.Account(t.Context(), "../repos/owner/repo"); !errors.Is(err, forge.ErrNoAccount) || len(github.Calls()) != asked {
		t.Fatalf("Account of a path = %v after %d calls, want ErrNoAccount without asking GitHub", err, len(github.Calls())-asked)
	}
	if _, err := f.AccountByID(t.Context(), "octocat"); !errors.Is(err, forge.ErrNoAccount) || len(github.Calls()) != asked {
		t.Fatalf("AccountByID of a login = %v, want ErrNoAccount without asking GitHub", err)
	}
	calls := strings.Join(github.Calls(), "\n")
	for _, want := range []string{"api --method GET users/OctoCat", "api --method GET user/583231"} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls missing %q:\n%s", want, calls)
		}
	}

	// A failure that is not GitHub's answer keeps its kind, so a caller never
	// takes an outage for an account that is gone.
	github.Fail("gh: Bad Gateway (HTTP 502)")
	if _, err := f.AccountByID(t.Context(), "583231"); errors.Is(err, forge.ErrNoAccount) || !forge.IsTransient(err) {
		t.Fatalf("AccountByID while GitHub fails = %v (%s), want a transient failure", err, forge.KindOf(err))
	}
}

func TestWithoutAnAppRunsUseTheRunnersCredentials(t *testing.T) {
	f := New(nil)
	if _, err := f.StepToken(t.Context(), repo); !errors.Is(err, forge.ErrNoStepToken) {
		t.Fatalf("StepToken = %v, want ErrNoStepToken", err)
	}
	if _, err := f.Identity(t.Context()); !errors.Is(err, forge.ErrNoIdentity) {
		t.Fatalf("Identity = %v, want ErrNoIdentity", err)
	}
}

func TestURLs(t *testing.T) {
	f := New(nil)
	if got := f.PRURL(repo, 42); got != "https://github.com/owner/repo/pull/42" {
		t.Fatalf("PR URL = %q", got)
	}
	if got := f.IssueURL(repo, 7); got != "https://github.com/owner/repo/issues/7" {
		t.Fatalf("issue URL = %q", got)
	}
}

// Parents and OnBase read the repository's commits: a merge of the base into
// the branch has the old head and the base's head as its parents, and only
// the base's commits are on the base.
func TestParentsAndOnBaseReadTheRepositorysCommits(t *testing.T) {
	github := fakegh.Install(t, "jidoka-bot")
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = dir
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	remote := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	git(root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	git(root, "init", "--quiet", "--initial-branch=main", work)
	git(work, "commit", "--quiet", "--allow-empty", "-m", "init")
	git(work, "switch", "--quiet", "-c", "jidoka/j_1")
	git(work, "commit", "--quiet", "--allow-empty", "-m", "change")
	old := git(work, "rev-parse", "HEAD")
	git(work, "switch", "--quiet", "main")
	git(work, "commit", "--quiet", "--allow-empty", "-m", "the base moves")
	base := git(work, "rev-parse", "HEAD")
	git(work, "switch", "--quiet", "jidoka/j_1")
	git(work, "merge", "--quiet", "--no-edit", "main")
	merged := git(work, "rev-parse", "HEAD")
	git(work, "push", "--quiet", remote, "main", "jidoka/j_1")
	github.SetRemote(remote)
	github.SetBranchPR("jidoka/j_1", 7, "OPEN", false)
	host := New(nil)

	if parents, err := host.Parents(t.Context(), repo, merged); err != nil || !slices.Equal(parents, []string{old, base}) {
		t.Fatalf("Parents = %q, %v; want %q", parents, err, []string{old, base})
	}
	if _, err := host.Parents(t.Context(), repo, strings.Repeat("0", 40)); !forge.IsNotFound(err) {
		t.Fatalf("Parents of a missing commit: err = %v", err)
	}
	for sha, want := range map[string]bool{base: true, old: false, merged: false} {
		if on, err := host.OnBase(t.Context(), repo, 7, sha); err != nil || on != want {
			t.Fatalf("OnBase(%s) = %t, %v; want %t", sha, on, err, want)
		}
	}
}
