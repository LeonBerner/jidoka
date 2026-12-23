package forgetest

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

type Host interface {
	Forge() forge.Forge
	Step() forge.Step
	Repo() forge.RepoRef

	SetRemote(path string)
	// AddPull opens a pull request into main. A fork's head is in another
	// repository.
	AddPull(head string, state forge.PRState, fork bool) int
	// AddPullInto opens one more pull request from head, into base. The branch
	// keeps the pull requests that it has.
	AddPullInto(head, base string, state forge.PRState) int
	Discuss(number int, reviews []Review, comments []forge.ReviewComment)
	SetCommits(number int, commits ...forge.Commit)
	// Land merges a pull request in the remote's own history.
	Land(number int, landing Landing)
	// FailCheck gives a pull request's head a failed CI job with that log.
	FailCheck(number int, log string) forge.Check
	// PassCheck gives a pull request's head a check with that name that passed.
	PassCheck(number int, name string)
	// RequireChecks makes the rules of main require checks with those names.
	RequireChecks(names ...string)
	Reran() []string
	AddAccount(login string) string
	RenameAccount(id, login string)
	SetPermission(id string, permission forge.Permission)
	RefuseBranchDeletion(refusal string)
	// FailMerge makes a merge of the pull request fail with a 502. With lands,
	// the merge lands first, as when a gateway loses the answer.
	FailMerge(number int, lands bool)
	// FailLookups makes every lookup fail from now on, as a forge's gateway does.
	FailLookups()

	// Closed has a pull request once for each request that closed it.
	Closed() []int
	DeletedBranches() []string
	Pull(number int) forge.PRChange
	Comments(number int) []string
	Labels(number int) []string
	Assignees(number int) []string
	// RefuseAssignees makes the forge leave out whom a pull request would be
	// assigned to, as it does an account that cannot be.
	RefuseAssignees()
	NoReply(id, login string) string
	RepoLabels() []forge.Label
}

// Landing is how a merge changed main.
type Landing struct {
	// MergeSHA is the commit that the forge records for the merge, and Brought
	// each commit that the merge added to main.
	MergeSHA string
	Brought  []string
	// Head is the head of the pull request, and MergeBase where it left main.
	Head, MergeBase string
}

type Review struct {
	Login   string
	Bot     bool
	State   forge.ReviewState
	Body    string
	At      time.Time
	Pending bool
	Lines   []forge.ReviewComment
}

const bot = "jidoka"

func Contract(t *testing.T, newHost func(t *testing.T) Host) {
	t.Helper()
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) { each.check(t, newHost(t)) })
	}
}

var cases = []struct {
	name  string
	check func(t *testing.T, h Host)
}{
	{"CloseClosesThePullRequestAndDeletesItsBranchOnce", closeOnce},
	{"CloseFailsWhenTheBranchCannotBeDeleted", closeRefused},
	{"FindPRAndBranchPRFindOnlyThePullRequestIntoTheBase", pullsIntoTwoBases},
	{"PRByNumberReadsAPullRequestWhateverItsBase", pullByNumber},
	{"MergeWithNoQueueMergesAndNamesTheMergeCommit", mergeWithNoQueue},
	{"DeleteBranchDeletesOnlyTheBranchOfAMergedPullRequest", deleteBranch},
	{"MergeReadsThePullRequestBackWhenTheAnswerIsLost", mergeAnswerLost},
	{"ParentsAndOnBaseReadTheRepositorysCommits", parentsAndOnBase},
	{"MergedPRsFindsTheCommitsOfAMergeASquashAndARebase", mergedPRs},
	{"BlobsAndFileReadTheRepositorysCommits", blobsAndFile},
	{"BranchExistsFindsOnlyABranchWithThatName", branchExists},
	{"ReviewCommentsReadReviewsTheDiffAndTheConversationOldestFirst", reviewComments},
	{"PullCommitsNameTheirAuthors", pullCommits},
	{"CheckOutputReadsTheLogOfAFailedCheck", checkOutput},
	{"RerunCheckRunsAFailedCheckAgainOrSaysItCannot", rerunCheck},
	{"UnmetRulesNameARequiredCheckThatHasNotRun", requiredChecks},
	{"AccountByIDFollowsARename", accountRename},
	{"PermissionIsTheAccountsAndNotTheLogins", permissions},
	{"ReadsIsWhetherTheAccountMayReadAPrivateRepository", reads},
	{"CreditIsTheLoginNowAndNeverTheirOwnAddress", credit},
	{"StepAssignsOnePersonMoreOrSaysItCannot", assign},
	{"CommentsAndLabelsGoOnThePullRequest", commentsAndLabels},
	{"PRURLLinksToThePullRequest", prURL},
	{"StepEditsAPullRequest", stepEdits},
	{"StepClonesTheRepository", stepClones},
}

func closeOnce(t *testing.T, h Host) {
	ctx, repo := t.Context(), h.Repo()
	open := h.AddPull("jidoka/j_1", forge.PROpen, false)
	fork := h.AddPull("feature", forge.PROpen, true)
	merged := h.AddPull("jidoka/j_2", forge.PRMerged, false)
	for _, number := range []int{open, open, fork, merged} {
		if err := h.Forge().Close(ctx, repo, number); err != nil {
			t.Fatalf("Close(%d) = %v", number, err)
		}
	}
	if found, err := h.Forge().FindPR(ctx, repo, "jidoka/j_1", ""); err != nil || found == nil || found.Number != open || !found.Closed || found.Merged {
		t.Fatalf("FindPR after Close = %+v, %v", found, err)
	}
	for number, want := range map[int]forge.PRState{fork: forge.PRClosed, merged: forge.PRMerged} {
		if found, err := h.Forge().PullRequest(ctx, repo, number); err != nil || found.State != want {
			t.Errorf("PullRequest(%d) = %+v, %v; want %s", number, found, err, want)
		}
	}
	if closed, deleted := h.Closed(), h.DeletedBranches(); !slices.Equal(closed, []int{open, fork}) || !slices.Equal(deleted, []string{"jidoka/j_1"}) {
		t.Fatalf("closed %v and deleted %q; want %d and the fork's %d closed once and only jidoka/j_1 deleted", closed, deleted, open, fork)
	}
}

func pullsIntoTwoBases(t *testing.T, h Host) {
	ctx, repo := t.Context(), h.Repo()
	const head = "jidoka/j_1"
	intoMain := h.AddPullInto(head, "main", forge.PROpen)
	intoRelease := h.AddPullInto(head, "release-2", forge.PROpen)
	// A newer pull request into another base never comes before the open one.
	h.AddPullInto(head, "release-2", forge.PRClosed)
	closed := h.AddPullInto(head, "release-3", forge.PRClosed)
	// An empty base is the default branch, which is main.
	for base, want := range map[string]int{"": intoMain, "main": intoMain, "release-2": intoRelease, "release-3": closed} {
		found, err := h.Forge().FindPR(ctx, repo, head, base)
		if err != nil || found == nil || found.Number != want || found.Head != head || found.Closed != (want == closed) {
			t.Errorf("FindPR into %q = %+v, %v; want #%d", base, found, err, want)
		}
		forStep, err := h.Step().BranchPR(ctx, repo, head, base)
		if err != nil || forStep == nil || forStep.Number != want || forStep.Head != head {
			t.Errorf("BranchPR into %q = %+v, %v; want #%d", base, forStep, err, want)
		}
	}
	if found, err := h.Forge().FindPR(ctx, repo, head, "develop"); err != nil || found != nil {
		t.Errorf("FindPR into a base with no pull request = %+v, %v", found, err)
	}
	if found, err := h.Step().BranchPR(ctx, repo, head, "develop"); err != nil || found != nil {
		t.Errorf("BranchPR into a base with no pull request = %+v, %v", found, err)
	}
}

func pullByNumber(t *testing.T, h Host) {
	ctx, repo := t.Context(), h.Repo()
	const head = "jidoka/j_1"
	h.AddPullInto(head, "main", forge.PROpen)
	moved := h.AddPullInto(head, "release-2", forge.PRClosed)
	fork := h.AddPull("feature", forge.PROpen, true)
	// Anyone can name a branch of a fork as a branch here, so a fork's pull
	// request has no head.
	for number, want := range map[int]string{moved: head, fork: ""} {
		found, err := h.Forge().PRByNumber(ctx, repo, number)
		if err != nil || found == nil || found.Number != number || found.Head != want || found.Closed != (number == moved) || found.Merged {
			t.Errorf("Forge.PRByNumber(%d) = %+v, %v; want the head %q", number, found, err, want)
		}
		forStep, err := h.Step().PRByNumber(ctx, repo, number)
		if err != nil || forStep == nil || forStep.Number != number || forStep.Head != want || (forStep.State == forge.PRClosed) != (number == moved) {
			t.Errorf("Step.PRByNumber(%d) = %+v, %v; want the head %q", number, forStep, err, want)
		}
	}
	if found, err := h.Forge().PRByNumber(ctx, repo, 999); err != nil || found != nil {
		t.Errorf("Forge.PRByNumber of no pull request = %+v, %v", found, err)
	}
	if found, err := h.Step().PRByNumber(ctx, repo, 999); err != nil || found != nil {
		t.Errorf("Step.PRByNumber of no pull request = %+v, %v", found, err)
	}
}

func closeRefused(t *testing.T, h Host) {
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	const refusal = "branch jidoka/j_1 is protected"
	h.RefuseBranchDeletion(refusal)
	if err := h.Forge().Close(t.Context(), h.Repo(), number); !forge.IsPermanent(err) || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("Close = %v (%s), want a permanent failure that says %q", err, forge.KindOf(err), refusal)
	}
}

func mergeWithNoQueue(t *testing.T, h Host) {
	ctx, repo := t.Context(), h.Repo()
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	open, err := h.Forge().PullRequest(ctx, repo, number)
	if err != nil || open.Queued {
		t.Fatalf("PullRequest = %+v, %v; want one not in a queue", open, err)
	}
	merged, err := h.Forge().Merge(ctx, repo, number, open.HeadSHA)
	if err != nil || merged.Queued || merged.MergeSHA == "" {
		t.Fatalf("Merge = %+v, %v; want merged with a merge commit", merged, err)
	}
	if found, err := h.Forge().PullRequest(ctx, repo, number); err != nil || found.State != forge.PRMerged || found.Queued || found.MergeSHA != merged.MergeSHA {
		t.Fatalf("PullRequest after Merge = %+v, %v; want merged as %s", found, err, merged.MergeSHA)
	}
}

func deleteBranch(t *testing.T, h Host) {
	ctx, repo := t.Context(), h.Repo()
	open := h.AddPull("jidoka/j_1", forge.PROpen, false)
	merged := h.AddPull("jidoka/j_2", forge.PRMerged, false)
	fork := h.AddPull("feature", forge.PRMerged, true)
	for _, number := range []int{open, merged, merged, fork} {
		if err := h.Forge().DeleteBranch(ctx, repo, number); err != nil {
			t.Fatalf("DeleteBranch(%d) = %v", number, err)
		}
	}
	if deleted := h.DeletedBranches(); !slices.Equal(deleted, []string{"jidoka/j_2"}) {
		t.Fatalf("deleted %q; want only the branch of merged pull request %d, once", deleted, merged)
	}
}

func checkOutput(t *testing.T, h Host) {
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	check := h.FailCheck(number, "\x1b[31m--- FAIL: TestAdd\x1b[0m\n    add_test.go:7: got 3\n")
	output, err := h.Forge().CheckOutput(t.Context(), h.Repo(), number, check)
	if err != nil || output.Truncated || !strings.Contains(output.Log, "--- FAIL: TestAdd") || !strings.Contains(output.Log, "add_test.go:7: got 3\n") {
		t.Fatalf("CheckOutput = %+v, %v", output, err)
	}
	unknown := forge.Check{Name: "another", Link: "https://ci.example.test/1"}
	if output, err := h.Forge().CheckOutput(t.Context(), h.Repo(), number, unknown); !errors.Is(err, forge.ErrNoCheckOutput) || !output.Empty() {
		t.Fatalf("CheckOutput of a check the head lacks = %+v, %v", output, err)
	}
}

func rerunCheck(t *testing.T, h Host) {
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	check := h.FailCheck(number, "--- FAIL: TestAdd\n")
	err := h.Forge().RerunCheck(t.Context(), h.Repo(), number, check)
	switch {
	case errors.Is(err, forge.ErrCannotRerun):
		if reran := h.Reran(); len(reran) != 0 {
			t.Fatalf("a forge that cannot run a check again ran %q", reran)
		}
	case err != nil:
		t.Fatalf("RerunCheck = %v", err)
	default:
		if reran := h.Reran(); !slices.Equal(reran, []string{check.Link}) {
			t.Fatalf("ran %q again; want %q", reran, check.Link)
		}
	}
	unknown := forge.Check{Name: "another", State: forge.CheckFail, Link: "https://ci.example.test/1"}
	if err := h.Forge().RerunCheck(t.Context(), h.Repo(), number, unknown); !errors.Is(err, forge.ErrCannotRerun) {
		t.Fatalf("RerunCheck of a check another service runs = %v, want ErrCannotRerun", err)
	}
}

func requiredChecks(t *testing.T, h Host) {
	ctx, repo := t.Context(), h.Repo()
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	h.PassCheck(number, "lint")
	if required, err := h.Forge().RequiredChecks(ctx, repo, number); err != nil || len(required) != 0 {
		t.Fatalf("RequiredChecks with no rules = %+v, %v; want none", required, err)
	}
	if unmet, err := h.Forge().UnmetRules(ctx, repo, number, forge.Account{}); err != nil || len(unmet) != 0 {
		t.Fatalf("UnmetRules with no rules = %q, %v; want none", unmet, err)
	}
	h.RequireChecks("build", "lint")
	required, err := h.Forge().RequiredChecks(ctx, repo, number)
	if err != nil {
		t.Fatalf("RequiredChecks = %v", err)
	}
	var names []string
	for _, check := range required {
		names = append(names, check.Name)
	}
	if slices.Sort(names); !slices.Equal(names, []string{"build", "lint"}) {
		t.Fatalf("RequiredChecks = %+v, want build and lint", required)
	}
	if unmet, err := h.Forge().UnmetRules(ctx, repo, number, forge.Account{}); err != nil || !slices.Equal(unmet, []string{forge.NotRunRule("build")}) {
		t.Fatalf("UnmetRules = %q, %v; want only %q", unmet, err, forge.NotRunRule("build"))
	}
	h.FailLookups()
	if required, err := h.Forge().RequiredChecks(ctx, repo, number); err == nil {
		t.Fatalf("RequiredChecks while the forge fails = %+v, want an error", required)
	}
}

func mergeAnswerLost(t *testing.T, h Host) {
	remote, work := newRemote(t)
	Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "init")
	heads := map[string]string{}
	for _, branch := range []string{"jidoka/j_1", "jidoka/j_2"} {
		Git(t, work, "switch", "--quiet", "-c", branch, "main")
		Git(t, work, "commit", "--quiet", "--allow-empty", "-m", branch)
		heads[branch] = Git(t, work, "rev-parse", "HEAD")
	}
	Git(t, work, "push", "--quiet", remote, "main", "jidoka/j_1", "jidoka/j_2")
	h.SetRemote(remote)
	ctx, repo := t.Context(), h.Repo()

	landed := h.AddPull("jidoka/j_1", forge.PROpen, false)
	h.FailMerge(landed, true)
	merged, err := forge.PullOn(h.Forge(), repo, landed).Merge(ctx, heads["jidoka/j_1"])
	if err != nil || merged.Queued || merged.MergeSHA == "" {
		t.Fatalf("Merge of a merge that landed = %+v, %v; want its merge commit and no error", merged, err)
	}
	if found, err := h.Forge().PullRequest(ctx, repo, landed); err != nil || found.State != forge.PRMerged || found.MergeSHA != merged.MergeSHA {
		t.Fatalf("PullRequest after Merge = %+v, %v; want merged with merge commit %q", found, err, merged.MergeSHA)
	}

	open := h.AddPull("jidoka/j_2", forge.PROpen, false)
	h.FailMerge(open, false)
	if merged, err := forge.PullOn(h.Forge(), repo, open).Merge(ctx, heads["jidoka/j_2"]); !forge.IsTransient(err) || merged != (forge.MergeResult{}) {
		t.Fatalf("Merge of a merge that did not land = %+v, %v (%s); want the transient error", merged, err, forge.KindOf(err))
	}
	if found, err := h.Forge().PullRequest(ctx, repo, open); err != nil || found.State != forge.PROpen {
		t.Fatalf("PullRequest after a failed Merge = %+v, %v; want open", found, err)
	}
}

func parentsAndOnBase(t *testing.T, h Host) {
	remote, work := newRemote(t)
	Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "init")
	Git(t, work, "switch", "--quiet", "-c", "jidoka/j_1")
	Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "change")
	old := Git(t, work, "rev-parse", "HEAD")
	Git(t, work, "switch", "--quiet", "main")
	Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "the base moves")
	base := Git(t, work, "rev-parse", "HEAD")
	Git(t, work, "switch", "--quiet", "jidoka/j_1")
	Git(t, work, "merge", "--quiet", "--no-edit", "main")
	merged := Git(t, work, "rev-parse", "HEAD")
	Git(t, work, "push", "--quiet", remote, "main", "jidoka/j_1")
	h.SetRemote(remote)
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	ctx, repo := t.Context(), h.Repo()

	if parents, err := h.Forge().Parents(ctx, repo, merged); err != nil || !slices.Equal(parents, []string{old, base}) {
		t.Fatalf("Parents = %q, %v; want %q", parents, err, []string{old, base})
	}
	if _, err := h.Forge().Parents(ctx, repo, strings.Repeat("0", 40)); !forge.IsNotFound(err) {
		t.Fatalf("Parents of a missing commit: err = %v", err)
	}
	for sha, want := range map[string]bool{base: true, old: false, merged: false} {
		if on, err := h.Forge().OnBase(ctx, repo, number, sha); err != nil || on != want {
			t.Fatalf("OnBase(%s) = %t, %v; want %t", sha, on, err, want)
		}
	}
}

func branchExists(t *testing.T, h Host) {
	remote, work := newRemote(t)
	Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "init")
	Git(t, work, "push", "--quiet", remote, "main", "main:release/1.2")
	h.SetRemote(remote)
	ctx, repo := t.Context(), h.Repo()
	for name, want := range map[string]bool{"main": true, "release/1.2": true, "release": false, "no-such-branch": false} {
		if got, err := h.Forge().BranchExists(ctx, repo, name); err != nil || got != want {
			t.Errorf("BranchExists(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
	h.FailLookups()
	if _, err := h.Forge().BranchExists(ctx, repo, "main"); err == nil {
		t.Error("BranchExists while the forge fails: err = nil, want the failure")
	}
}

func blobsAndFile(t *testing.T, h Host) {
	remote, work := newRemote(t)
	commit := func(files map[string]string) string {
		t.Helper()
		for path, content := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(work, path)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, path), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		Git(t, work, "add", "--all")
		Git(t, work, "commit", "--quiet", "-m", "change")
		Git(t, work, "push", "--quiet", remote, "main")
		return Git(t, work, "rev-parse", "HEAD")
	}
	const setup, setupBefore = ".jidoka/setup.yaml", "run: npm ci\n"
	setupAfter := "run: |\n  echo \"warm\" \\\n    && npm ci\n"
	old := commit(map[string]string{setup: setupBefore, "go.sum": "v1\n", "tools/x": "x\n"})
	tip := commit(map[string]string{setup: setupAfter, "package-lock.json": "{}"})
	h.SetRemote(remote)
	ctx, repo := t.Context(), h.Repo()

	paths := []string{setup, "go.sum", "package-lock.json", "missing.lock", "tools"}
	for ref, want := range map[string]struct {
		commit string
		files  []string
	}{
		"main": {tip, []string{setup, "go.sum", "package-lock.json"}},
		old:    {old, []string{setup, "go.sum"}},
	} {
		commit, blobs, err := h.Forge().Blobs(ctx, repo, ref, paths)
		wantBlobs := map[string]string{}
		for _, path := range want.files {
			wantBlobs[path] = Git(t, remote, "rev-parse", want.commit+":"+path)
		}
		if err != nil || commit != want.commit || !maps.Equal(blobs, wantBlobs) {
			t.Errorf("Blobs at %s = %s, %v, %v; want %s, %v", ref, commit, blobs, err, want.commit, wantBlobs)
		}
	}
	if _, _, err := h.Forge().Blobs(ctx, repo, "no-such-branch", paths); !forge.IsNotFound(err) {
		t.Errorf("Blobs at a branch the repository lacks: err = %v, want not found", err)
	}

	for _, read := range []struct{ commit, path, want string }{
		{old, setup, setupBefore},
		{tip, setup, setupAfter},
		{tip, "package-lock.json", "{}"},
	} {
		if got, err := h.Forge().File(ctx, repo, read.commit, read.path); err != nil || string(got) != read.want {
			t.Errorf("File(%s at %s) = %q, %v; want %q", read.path, read.commit, got, err, read.want)
		}
	}
	for _, path := range []string{"missing.lock", "tools"} {
		if _, err := h.Forge().File(ctx, repo, tip, path); !errors.Is(err, forge.ErrNoFile) {
			t.Errorf("File(%s) err = %v, want ErrNoFile", path, err)
		}
	}
}

func reviewComments(t *testing.T, h Host) {
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	at := func(minute int) time.Time { return time.Date(2026, 11, 20, 10, minute, 0, 0, time.UTC) }
	alice, jidoka, carol := forge.Account{Login: "alice"}, forge.Account{Login: bot, Bot: true}, forge.Account{Login: "carol"}
	h.Discuss(number, []Review{
		{Login: "alice", State: forge.ReviewChangesRequested, Body: "Wrap the error.", At: at(3), Lines: []forge.ReviewComment{{Path: "main.go", Line: 12, Body: "Use errors.Is here.", At: at(1)}}},
		{Login: "alice", State: forge.ReviewCommented, At: at(5)},
		{Login: "bob", Body: "A draft only its author sees.", Pending: true, Lines: []forge.ReviewComment{{Path: "main.go", Body: "Draft line."}}},
		{Login: "carol", State: forge.ReviewApproved, Body: "Ship it.", At: at(7), Lines: []forge.ReviewComment{{Path: "go.mod", Body: "Nice.", At: at(7)}}},
		{Login: "carol", State: forge.ReviewCommented, Body: "One question.", At: at(8)},
	}, []forge.ReviewComment{
		{Account: jidoka, Body: "Merge gate: low risk.", At: at(2)},
		{Body: "From an account that is gone.", At: at(4)},
		{Account: carol, Body: "Please keep the old flag.", At: at(6)},
	})
	comments, err := h.Forge().ReviewComments(t.Context(), h.Repo(), number)
	if err != nil {
		t.Fatal(err)
	}
	const review, diff, conversation = forge.CommentReview, forge.CommentDiff, forge.CommentConversation
	want := []forge.ReviewComment{
		{Account: alice, Kind: diff, Review: forge.ReviewChangesRequested, Body: "Use errors.Is here.", Path: "main.go", Line: 12, At: at(1), PostedAt: at(3)},
		{Account: jidoka, Kind: conversation, Body: "Merge gate: low risk.", At: at(2), PostedAt: at(2)},
		{Account: alice, Kind: review, Review: forge.ReviewChangesRequested, Body: "Wrap the error.", At: at(3), PostedAt: at(3)},
		{Kind: conversation, Body: "From an account that is gone.", At: at(4), PostedAt: at(4)},
		{Account: carol, Kind: conversation, Body: "Please keep the old flag.", At: at(6), PostedAt: at(6)},
		{Account: carol, Kind: review, Review: forge.ReviewApproved, Body: "Ship it.", At: at(7), PostedAt: at(7)},
		{Account: carol, Kind: diff, Review: forge.ReviewApproved, Body: "Nice.", Path: "go.mod", At: at(7), PostedAt: at(7)},
		{Account: carol, Kind: review, Review: forge.ReviewCommented, Body: "One question.", At: at(8), PostedAt: at(8)},
	}
	ids, links, accounts := map[string]bool{}, map[string]bool{}, map[string]string{}
	for index, comment := range comments {
		ids[comment.ID], links[comment.URL] = true, true
		login, id := comment.Account.Login, comment.Account.ID
		if known, ok := accounts[login]; ok && known != id || (login == "") != (id == "") {
			t.Errorf("account %q has the ID %q and %q", login, known, id)
		}
		accounts[login] = id
		// Each forge has its own IDs and links, and times in its own zone.
		comments[index].ID, comments[index].URL, comments[index].Account.ID = "", "", ""
		comments[index].At, comments[index].PostedAt = comment.At.UTC(), comment.PostedAt.UTC()
	}
	if !slices.Equal(comments, want) {
		t.Fatalf("comments = %+v\nwant %+v", comments, want)
	}
	if ids[""] || len(ids) != len(want) || links[""] || len(links) != len(want) {
		t.Fatalf("IDs %v and links %v, want one of its own for each comment", ids, links)
	}
	if accounts["alice"] == accounts["carol"] {
		t.Fatalf("accounts = %v, want an ID of its own for each", accounts)
	}
}

func pullCommits(t *testing.T, h Host) {
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	want := []forge.Commit{
		{SHA: "aaa", Login: bot, Bot: true, At: at, Message: "Add the feature"},
		{SHA: "bbb", Login: "alice", At: at.Add(time.Hour), Message: "Wrap the error"},
		{SHA: "ccc", At: at.Add(2 * time.Hour), Message: "From an email no account has"},
	}
	h.SetCommits(number, want...)
	commits, err := h.Forge().PullCommits(t.Context(), h.Repo(), number)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(commits, want, func(a, b forge.Commit) bool {
		return a.At.Equal(b.At) && a.SHA == b.SHA && a.Login == b.Login && a.Bot == b.Bot && a.Message == b.Message && strings.Contains(a.URL, b.SHA)
	}) {
		t.Fatalf("commits = %+v\nwant %+v, each linked", commits, want)
	}
}

func accountRename(t *testing.T, h Host) {
	ctx, f := t.Context(), h.Forge()
	id := h.AddAccount("octocat")
	if found, err := f.Account(ctx, "OctoCat"); err != nil || found != (forge.Account{ID: id, Login: "octocat"}) {
		t.Fatalf("Account = %+v, %v", found, err)
	}
	h.RenameAccount(id, "octo-renamed")
	if _, err := f.Account(ctx, "octocat"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("Account of the old login = %v, want ErrNoAccount", err)
	}
	if found, err := f.AccountByID(ctx, id); err != nil || found != (forge.Account{ID: id, Login: "octo-renamed"}) {
		t.Fatalf("AccountByID = %+v, %v", found, err)
	}
	if _, err := f.AccountByID(ctx, "999999999"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("AccountByID of no account = %v, want ErrNoAccount", err)
	}

	h.FailLookups()
	if _, err := f.Account(ctx, "octo-renamed"); errors.Is(err, forge.ErrNoAccount) || !forge.IsTransient(err) {
		t.Fatalf("Account while the forge fails = %v (%s), want a transient failure", err, forge.KindOf(err))
	}
	if _, err := f.AccountByID(ctx, id); errors.Is(err, forge.ErrNoAccount) || !forge.IsTransient(err) {
		t.Fatalf("AccountByID while the forge fails = %v (%s), want a transient failure", err, forge.KindOf(err))
	}
	if _, err := f.Account(ctx, "../repos/owner/repo"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("Account of a path = %v, want ErrNoAccount without asking the forge", err)
	}
	if _, err := f.AccountByID(ctx, "octocat"); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("AccountByID of a login = %v, want ErrNoAccount without asking the forge", err)
	}
}

func permissions(t *testing.T, h Host) {
	ctx, f := t.Context(), h.Forge()
	want := func(id, login string, want forge.Permission) {
		t.Helper()
		if got, err := f.Permission(ctx, h.Repo(), forge.Account{ID: id, Login: login}); err != nil || got != want {
			t.Errorf("Permission of %s = %q, %v; want %q", login, got, err, want)
		}
	}
	for login, level := range map[string]forge.Permission{"ann": forge.PermissionRead, "ben": forge.PermissionWrite} {
		id := h.AddAccount(login)
		h.SetPermission(id, level)
		want(id, login, level)
	}
	want(h.AddAccount("dan"), "dan", forge.PermissionNone)
	want("999999999", "nobody", forge.PermissionNone)

	renamed := h.AddAccount("eve")
	h.SetPermission(renamed, forge.PermissionWrite)
	h.RenameAccount(renamed, "eve-renamed")
	want(renamed, "eve", forge.PermissionWrite)

	replaced, taker := h.AddAccount("fay"), h.AddAccount("gus")
	h.SetPermission(replaced, forge.PermissionRead)
	h.SetPermission(taker, forge.PermissionWrite)
	h.RenameAccount(replaced, "fay-renamed")
	h.RenameAccount(taker, "fay")
	want(replaced, "fay", forge.PermissionRead)

	late := h.AddAccount("hal")
	h.FailLookups()
	if got, err := f.Permission(ctx, h.Repo(), forge.Account{ID: late, Login: "hal"}); !forge.IsTransient(err) || got != "" {
		t.Errorf("Permission while the forge fails = %q, %v; want a transient failure", got, err)
	}
}

func reads(t *testing.T, h Host) {
	ctx, f := t.Context(), h.Forge()
	for login, level := range map[string]forge.Permission{"ann": forge.PermissionRead, "ben": forge.PermissionWrite, "dan": forge.PermissionNone} {
		id := h.AddAccount(login)
		h.SetPermission(id, level)
		if may, err := f.Reads(ctx, h.Repo(), forge.Account{ID: id, Login: login}); err != nil || may != (level != forge.PermissionNone) {
			t.Errorf("Reads of %s with %s = %v, %v", login, level, may, err)
		}
		if may, err := f.ReadsAll(ctx, h.Repo(), forge.Account{ID: id, Login: login}); err != nil || may != (level != forge.PermissionNone) {
			t.Errorf("ReadsAll of %s with %s = %v, %v", login, level, may, err)
		}
	}
	if may, err := f.ReadsAll(ctx, h.Repo(), forge.Account{ID: "999999999", Login: "nobody"}); err != nil || may {
		t.Errorf("ReadsAll of an account that is gone = %v, %v; want no", may, err)
	}
	if may, err := f.Reads(ctx, h.Repo(), forge.Account{ID: "999999999", Login: "nobody"}); err != nil || may {
		t.Errorf("Reads of an account that is gone = %v, %v; want no", may, err)
	}
	late := h.AddAccount("hal")
	h.FailLookups()
	if may, err := f.Reads(ctx, h.Repo(), forge.Account{ID: late, Login: "hal"}); !forge.IsTransient(err) || may {
		t.Errorf("Reads while the forge fails = %v, %v; want a transient failure", may, err)
	}
	if may, err := f.ReadsAll(ctx, h.Repo(), forge.Account{ID: late, Login: "hal"}); !forge.IsTransient(err) || may {
		t.Errorf("ReadsAll while the forge fails = %v, %v; want a transient failure", may, err)
	}
}

func credit(t *testing.T, h Host) {
	ctx, f := t.Context(), h.Forge()
	id := h.AddAccount("Octocat")
	h.RenameAccount(id, "Octo-Renamed")
	h.AddAccount("impostor")
	got, err := f.Credit(ctx, h.Repo(), forge.Account{ID: id, Login: "impostor"})
	if want := (forge.Identity{Name: "Octo-Renamed", Email: h.NoReply(id, "Octo-Renamed")}); err != nil || got != want {
		t.Fatalf("Credit = %+v, %v; want %+v", got, err, want)
	}
	if got, err := f.Credit(ctx, h.Repo(), forge.Account{ID: "999999999", Login: "impostor"}); !errors.Is(err, forge.ErrNoAccount) {
		t.Fatalf("Credit of no account = %+v, %v; want ErrNoAccount", got, err)
	}
	h.FailLookups()
	if got, err := f.Credit(ctx, h.Repo(), forge.Account{ID: id}); !forge.IsTransient(err) {
		t.Fatalf("Credit while the forge fails = %+v, %v; want a transient failure", got, err)
	}
}

func assign(t *testing.T, h Host) {
	ctx, repo, step := t.Context(), h.Repo(), h.Step()
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	for _, login := range []string{"ana", "ben"} {
		if err := step.Assign(ctx, repo, number, login); err != nil {
			t.Fatal(err)
		}
	}
	if got := slices.Sorted(slices.Values(h.Assignees(number))); !slices.Equal(got, []string{"ana", "ben"}) {
		t.Fatalf("assignees = %q, want both", got)
	}
	h.RefuseAssignees()
	if err := step.Assign(ctx, repo, number, "cat"); !forge.IsPermanent(err) || !strings.Contains(err.Error(), "cat") {
		t.Fatalf("Assign of someone the forge leaves out = %v, want a permanent failure that names them", err)
	}
}

func commentsAndLabels(t *testing.T, h Host) {
	ctx, repo, f, step := t.Context(), h.Repo(), h.Forge(), h.Step()
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	gate := forge.Label{Name: "jidoka: merge gate", Color: "0e8a16", Description: "Jidoka's merge gate"}
	for range 2 {
		if err := step.EnsureLabel(ctx, repo, gate); err != nil {
			t.Fatal(err)
		}
	}
	if labels := h.RepoLabels(); !slices.Equal(labels, []forge.Label{gate}) {
		t.Fatalf("repository labels = %+v, want %+v once", labels, gate)
	}
	if err := step.EnsureLabel(ctx, repo, forge.Label{Name: "x", Color: "bad"}); err == nil {
		t.Fatal("EnsureLabel accepted a color the forge refuses")
	}
	if err := f.Comment(ctx, repo, number, "Merged."); err != nil {
		t.Fatal(err)
	}
	if err := step.Comment(ctx, repo, number, "Approved."); err != nil {
		t.Fatal(err)
	}
	if comments := h.Comments(number); !slices.Equal(comments, []string{"Merged.\n\n" + forge.Marker, "Approved.\n\n" + forge.Marker}) {
		t.Fatalf("comments = %q", comments)
	}
	for _, label := range []struct {
		by          string
		add, remove func(context.Context, forge.RepoRef, int, string) error
	}{{"forge", f.AddLabel, f.RemoveLabel}, {"step", step.AddLabel, step.RemoveLabel}} {
		if err := label.add(ctx, repo, number, gate.Name); err != nil || !slices.Equal(h.Labels(number), []string{gate.Name}) {
			t.Fatalf("labels after the %s added one = %q, %v", label.by, h.Labels(number), err)
		}
		if err := label.remove(ctx, repo, number, gate.Name); err != nil || len(h.Labels(number)) != 0 {
			t.Fatalf("labels after the %s removed it = %q, %v", label.by, h.Labels(number), err)
		}
	}
}

func prURL(t *testing.T, h Host) {
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	found, err := h.Forge().PullRequest(t.Context(), h.Repo(), number)
	if err != nil || found.URL == "" || h.Forge().PRURL(h.Repo(), number) != found.URL || h.Step().PRURL(h.Repo(), number) != found.URL {
		t.Fatalf("PRURL = %q and a step's %q, want the forge's link %q (%v)", h.Forge().PRURL(h.Repo(), number), h.Step().PRURL(h.Repo(), number), found.URL, err)
	}
}

func stepEdits(t *testing.T, h Host) {
	number := h.AddPull("jidoka/j_1", forge.PROpen, false)
	for _, edit := range []struct{ change, want forge.PRChange }{
		{forge.PRChange{Title: "New title", Body: "New body"}, forge.PRChange{Base: "main", Title: "New title", Body: "New body"}},
		{forge.PRChange{Base: "release", Title: "Newer title", Body: "Newer body"}, forge.PRChange{Base: "release", Title: "Newer title", Body: "Newer body"}},
	} {
		if err := h.Step().EditPR(t.Context(), h.Repo(), number, edit.change); err != nil {
			t.Fatal(err)
		}
		if got := h.Pull(number); got != edit.want {
			t.Fatalf("after EditPR(%+v) the pull request is %+v, want %+v", edit.change, got, edit.want)
		}
	}
}

func stepClones(t *testing.T, h Host) {
	remote, work := newRemote(t)
	Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "init")
	Git(t, work, "push", "--quiet", remote, "main")
	h.SetRemote(remote)
	directory := t.TempDir()
	if err := h.Step().Clone(t.Context(), h.Repo(), directory); err != nil {
		t.Fatal(err)
	}
	if head := Git(t, directory, "rev-parse", "HEAD"); head != Git(t, remote, "rev-parse", "main") {
		t.Fatalf("cloned HEAD = %s", head)
	}
	if _, err := os.Stat(filepath.Join(directory, ".git")); err != nil {
		t.Fatalf("the clone is not in the directory itself: %v", err)
	}
}

func newRemote(t *testing.T) (remote, work string) {
	t.Helper()
	root := t.TempDir()
	remote, work = filepath.Join(root, "origin.git"), filepath.Join(root, "work")
	Git(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	Git(t, root, "init", "--quiet", "--initial-branch=main", work)
	return remote, work
}

func Git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}
