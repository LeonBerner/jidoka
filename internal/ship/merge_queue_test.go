package ship

import (
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
)

func queuedPull(t *testing.T) (*forgetest.Pull, forge.Pull) {
	t.Helper()
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 7, URL: "https://github.com/o/r/pull/7", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "head"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckPass}},
		Queue:  true,
	}
	host := forgetest.New()
	host.SetPull("o/r", pull)
	repo, err := forge.ParseRepo("o/r")
	if err != nil {
		t.Fatal(err)
	}
	return pull, forge.PullOn(host, repo, 7)
}

func TestAQueuedPullRequestWaitsAndTheQueuesMergeIsJidokas(t *testing.T) {
	pull, on := queuedPull(t)
	now := time.Now()
	look, err := LookOnce(t.Context(), on, Watch{Since: now.Add(-time.Hour), Head: "head"}, now)
	if err != nil || look.Outcome != Waiting || look.Watch.Queued != "head" {
		t.Fatalf("look = %+v, %v; want waiting in the queue at head", look, err)
	}
	look, err = LookOnce(t.Context(), on, look.Watch, now)
	if err != nil || look.Outcome != Waiting || len(pull.Merged) != 1 {
		t.Fatalf("look = %+v, %v, merges %q; want waiting with the merge sent once", look, err, pull.Merged)
	}
	pull.PR.State, pull.PR.Queued, pull.PR.MergeSHA = forge.PRMerged, false, "queue-merge"
	look, err = LookOnce(t.Context(), on, look.Watch, now)
	if err != nil || look.Outcome != Merged || look.MergeSHA != "queue-merge" || pull.BranchDeleted != 1 {
		t.Fatalf("look = %+v, %v, branch deleted %d times; want merged as the queue's commit, and the branch deleted", look, err, pull.BranchDeleted)
	}
}

func TestAPullRequestThatAPersonQueuedWaitsAndIsNotSentAgain(t *testing.T) {
	pull, on := queuedPull(t)
	pull.PR.Queued = true
	now := time.Now()
	look, err := LookOnce(t.Context(), on, Watch{Since: now.Add(-time.Hour), Head: "head"}, now)
	if err != nil || look.Outcome != Waiting || look.Watch.Queued != "head" || len(pull.Merged) != 0 {
		t.Fatalf("look = %+v, %v, merges %q; want waiting in the queue with no merge sent", look, err, pull.Merged)
	}
}

func TestAPullRequestThatTheQueueRemovedIsLeftOpen(t *testing.T) {
	pull, on := queuedPull(t)
	now := time.Now()
	look, err := LookOnce(t.Context(), on, Watch{Since: now, Head: "head", Queued: "head"}, now)
	if err != nil || look.Outcome != LeftOpen || !strings.Contains(look.Message, "merge queue") {
		t.Fatalf("look = %+v, %v; want left open because the queue removed it", look, err)
	}
	if len(pull.Merged) != 0 {
		t.Fatalf("merges %q; want none sent again", pull.Merged)
	}
}

func TestAMergeAtAnotherHeadThanTheQueuedOneIsNotJidokas(t *testing.T) {
	pull, on := queuedPull(t)
	pull.PR.State, pull.PR.HeadSHA, pull.PR.MergeSHA = forge.PRMerged, "pushed", "queue-merge"
	now := time.Now()
	look, err := LookOnce(t.Context(), on, Watch{Since: now, Head: "head", Queued: "head"}, now)
	if err != nil || look.Outcome != Settled || pull.BranchDeleted != 0 {
		t.Fatalf("look = %+v, %v; want settled, for the merge to count as the forge's", look, err)
	}
}
