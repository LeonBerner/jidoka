package github

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func TestMergeOnABranchWithAMergeQueuePutsThePullRequestInTheQueue(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetMergeQueue()
	github.SetBranchPR("jidoka/j_1", 7, "OPEN", false)
	f, ctx := New(nil), t.Context()

	open, err := f.PullRequest(ctx, repo, 7)
	if err != nil || open.Queued || open.MergeState != forge.MergeReady {
		t.Fatalf("PullRequest = %+v, %v; want ready and not queued, though GitHub reads it as blocked", open, err)
	}
	for range 2 {
		merged, err := f.Merge(ctx, repo, 7, open.HeadSHA)
		if err != nil || merged != (forge.MergeResult{Queued: true}) {
			t.Fatalf("Merge = %+v, %v; want queued", merged, err)
		}
	}
	var merges []string
	for _, call := range github.Calls() {
		if strings.HasPrefix(call, "pr merge") {
			merges = append(merges, call)
		}
	}
	if len(merges) != 1 || strings.Contains(merges[0], "--delete-branch") || !github.Queued(7) {
		t.Fatalf("merges = %q; want one with no --delete-branch, and the pull request queued", merges)
	}
	if found, err := f.PullRequest(ctx, repo, 7); err != nil || !found.Queued || found.State != forge.PROpen {
		t.Fatalf("PullRequest = %+v, %v; want open in the queue", found, err)
	}

	github.MergeFromQueue(7, "queuemerge")
	found, err := f.PullRequest(ctx, repo, 7)
	if err != nil || found.State != forge.PRMerged || found.Queued || found.MergeSHA != "queuemerge" {
		t.Fatalf("PullRequest = %+v, %v; want merged as the queue's commit", found, err)
	}
	if err := f.DeleteBranch(ctx, repo, 7); err != nil {
		t.Fatal(err)
	}
	if deleted := github.DeletedBranches(); !slices.Equal(deleted, []string{"jidoka/j_1"}) {
		t.Fatalf("deleted %q; want the branch that the queue left", deleted)
	}
}

func TestAPullRequestTheQueueRemovedIsOpenAgain(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetMergeQueue()
	github.SetBranchPR("jidoka/j_1", 7, "OPEN", false)
	f, ctx := New(nil), t.Context()
	if _, err := f.Merge(ctx, repo, 7, "fakehead"); err != nil {
		t.Fatal(err)
	}
	github.RemoveFromQueue(7)
	if found, err := f.PullRequest(ctx, repo, 7); err != nil || found.Queued || found.State != forge.PROpen {
		t.Fatalf("PullRequest = %+v, %v; want open and out of the queue", found, err)
	}
}

func TestDeleteBranchLeavesItToARepositoryThatDeletesBranchesOnMerge(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetRepository(map[string]any{"default_branch": "main", "delete_branch_on_merge": true})
	github.SetBranchPR("jidoka/j_1", 7, "MERGED", false)
	if err := New(nil).DeleteBranch(t.Context(), repo, 7); err != nil {
		t.Fatal(err)
	}
	if deleted := github.DeletedBranches(); len(deleted) != 0 {
		t.Fatalf("deleted %q; want none", deleted)
	}
}
