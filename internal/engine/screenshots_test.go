package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// screenshotsRows are the drops of a job's screenshots its outbox holds, oldest first.
func screenshotsRows(t *testing.T, e *Engine, jobID string) []jobstore.Delivery {
	t.Helper()
	rows, err := e.Store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	var drops []jobstore.Delivery
	for _, row := range rows {
		if row.Kind == jobstore.DeliverScreenshots {
			drops = append(drops, row)
		}
	}
	return drops
}

// A job that ends deletes the branch its screenshots were pushed to, and only that branch.
func TestAJobThatEndsDeletesItsScreenshotsBranch(t *testing.T) {
	e := newEngine(t)
	fake := fakeForge(e)
	job := newJob(t, e, "api")
	screenshots := ship.ScreenshotsBranch(job.ID)
	fake.AddBranch("owner/repo", screenshots)
	fake.AddBranch("owner/repo", "jidoka/"+job.ID)

	failRun(t, e, assignRun(t, e))
	deliver(t, e)
	if fake.HasBranch("owner/repo", screenshots) || !fake.HasBranch("owner/repo", "jidoka/"+job.ID) {
		t.Fatalf("screenshots branch kept = %t, job branch kept = %t, want only the job branch kept",
			fake.HasBranch("owner/repo", screenshots), fake.HasBranch("owner/repo", "jidoka/"+job.ID))
	}
	if rows := screenshotsRows(t, e, job.ID); len(rows) != 1 || rows[0].DeliveredAt == nil || rows[0].LastError != "" {
		t.Fatalf("rows = %+v, want one delivered", rows)
	}
}

// Most jobs never push screenshots. Their drop finds no branch, which is what it wanted.
func TestADropThatFindsNoBranchIsDelivered(t *testing.T) {
	e := newEngine(t)
	asked := 0
	fakeForge(e).DeleteBranchFunc = func(context.Context, forge.RepoRef, string) error {
		asked++
		return nil
	}
	job := newJob(t, e, "api")
	failRun(t, e, assignRun(t, e))
	deliver(t, e)
	deliver(t, e)
	if rows := screenshotsRows(t, e, job.ID); asked != 1 || len(rows) != 1 || rows[0].DeliveredAt == nil || rows[0].Attempts != 0 {
		t.Fatalf("asked %d times, rows = %+v, want one delivered on the first try", asked, rows)
	}
}

// A job in review keeps its screenshots, which its pull request shows, until the pull request
// merges.
func TestAJobInReviewKeepsItsScreenshotsUntilItsPullRequestMerges(t *testing.T) {
	e, github, job := jobWithOpenPR(t)
	fake := fakeForge(e)
	screenshots := ship.ScreenshotsBranch(job.ID)
	fake.AddBranch("owner/repo", screenshots)

	checkPRs(t, e)
	deliver(t, e)
	if got := state(t, e, job.ID); got != jobs.PRReady || !fake.HasBranch("owner/repo", screenshots) {
		t.Fatalf("state = %s, screenshots kept = %t, want pr_ready with them kept", got, fake.HasBranch("owner/repo", screenshots))
	}

	github.pr = forge.PR{Number: 42, Merged: true}
	checkPRs(t, e)
	deliver(t, e)
	if got := state(t, e, job.ID); got != jobs.Done || fake.HasBranch("owner/repo", screenshots) {
		t.Fatalf("state = %s, screenshots kept = %t, want done with them deleted", got, fake.HasBranch("owner/repo", screenshots))
	}
}

// A job cancelled in review has ended, but its pull request stays open and shows the screenshots.
// The job's workflow still looks at that pull request, and the look that sees it closed deletes
// them.
func TestACancelledJobKeepsItsScreenshotsUntilItsPullRequestCloses(t *testing.T) {
	e, github, job := jobWithOpenPR(t)
	fake := fakeForge(e)
	screenshots := ship.ScreenshotsBranch(job.ID)
	fake.AddBranch("owner/repo", screenshots)
	if _, err := e.Store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}

	checkPRs(t, e)
	deliver(t, e)
	if !fake.HasBranch("owner/repo", screenshots) {
		t.Fatal("a cancelled job deleted the screenshots its open pull request shows")
	}

	github.pr = forge.PR{Number: 42, Closed: true}
	checkPRs(t, e)
	deliver(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Cancelled || got.PRState != jobs.PRClosed || fake.HasBranch("owner/repo", screenshots) {
		t.Fatalf("job = %s with pull request %q, screenshots kept = %t, want cancelled and closed with them deleted", got.State, got.PRState, fake.HasBranch("owner/repo", screenshots))
	}
}

// A forge that fails for now is asked again with the outbox's backoff. One that refuses for good
// ends the row and keeps why.
func TestADropRetriesAnOutageAndEndsOnARefusal(t *testing.T) {
	e := newEngine(t)
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }
	failure := forge.Classify(forge.Transient, errors.New("gh: Bad Gateway (HTTP 502)"))
	fakeForge(e).DeleteBranchFunc = func(context.Context, forge.RepoRef, string) error { return failure }
	job := newJob(t, e, "api")
	failRun(t, e, assignRun(t, e))

	deliver(t, e)
	if row := screenshotsRows(t, e, job.ID)[0]; row.DeliveredAt != nil || row.Attempts != 1 || row.LastError != failure.Error() {
		t.Fatalf("row = %+v, want it owed after one failed attempt", row)
	}
	failure = forge.Classify(forge.Permanent, errors.New("gh: Resource not accessible by integration (HTTP 403)"))
	now = now.Add(retryAfter(1))
	deliver(t, e)
	if row := screenshotsRows(t, e, job.ID)[0]; row.DeliveredAt == nil || row.LastError != failure.Error() {
		t.Fatalf("row = %+v, want it ended with %q kept", row, failure)
	}
}

// The drop is written with the event that ends the job, so a control plane that stops before it
// sends the row leaves it to the next, which deletes the branch.
func TestADropOutlivesACrashBeforeItIsSent(t *testing.T) {
	first := newEngine(t)
	fake := fakeForge(first)
	job := newJob(t, first, "api")
	screenshots := ship.ScreenshotsBranch(job.ID)
	fake.AddBranch("owner/repo", screenshots)
	failRun(t, first, assignRun(t, first))

	next := New(Options{Store: first.Store, Runs: first.Runs, Snapshots: first.Snapshots, Factory: first.Factory, Forges: first.Forges, RunTimeout: time.Hour, Handle: "jidoka-bot"})
	deliver(t, next)
	if fake.HasBranch("owner/repo", screenshots) {
		t.Fatal("the next control plane left the screenshots branch")
	}
}

// A worker that dies after the forge deleted the branch and before it marked the row sends the
// row again once its claim runs out. The branch is gone by then, so the second send converges.
func TestACrashAfterDeletingTheBranchSendsTheDropAgainAndConverges(t *testing.T) {
	e := newEngine(t)
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }
	fake := fakeForge(e)
	job := newJob(t, e, "api")
	screenshots := ship.ScreenshotsBranch(job.ID)
	fake.AddBranch("owner/repo", screenshots)
	failRun(t, e, assignRun(t, e))

	crashed, die := context.WithCancel(t.Context())
	defer die()
	sends := 0
	fake.DeleteBranchFunc = func(context.Context, forge.RepoRef, string) error {
		if sends++; sends == 1 {
			die()
		}
		return nil
	}
	deliverOn(t, e, crashed)
	if row := screenshotsRows(t, e, job.ID)[0]; row.DeliveredAt != nil || fake.HasBranch("owner/repo", screenshots) {
		t.Fatalf("row = %+v, branch kept = %t, want the branch gone and the row still owed", row, fake.HasBranch("owner/repo", screenshots))
	}

	now = now.Add(deliveryHold + time.Second)
	deliver(t, e)
	if row := screenshotsRows(t, e, job.ID)[0]; sends != 2 || row.DeliveredAt == nil || row.LastError != "" {
		t.Fatalf("sends = %d, row = %+v, want a second send that delivers it", sends, row)
	}
}
