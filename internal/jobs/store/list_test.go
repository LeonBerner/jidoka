package jobstore

import (
	"fmt"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestListJobsLimitsToTheNewest(t *testing.T) {
	store := openStore(t)
	for index := range maxListedJobs + 2 {
		createJob(t, store, fmt.Sprintf("api:%d", index))
	}
	listed, err := store.ListJobs(t.Context(), JobFilter{})
	if err != nil || len(listed) != maxListedJobs {
		t.Fatalf("count = %d, err = %v", len(listed), err)
	}
}

func TestListJobsPutsANewerFinishedJobFirst(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return start })
	active := createJob(t, store, "api:active")
	store.SetClock(func() time.Time { return start.Add(time.Minute) })
	finished := createJob(t, store, "api:finished")
	if _, err := store.Cancel(t.Context(), finished.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListJobs(t.Context(), JobFilter{})
	if err != nil || len(listed) != 2 {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	if listed[0].ID != finished.ID || listed[1].ID != active.ID {
		t.Fatalf("order = %s, %s, want %s first", listed[0].ID, listed[1].ID, finished.ID)
	}
}

func TestListJobsPagePaginatesBeyondDefaultLimit(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const totalJobs = maxListedJobs + 15
	createdIDs := make([]string, 0, totalJobs)
	for index := range totalJobs {
		at := start.Add(time.Duration(index) * time.Second)
		store.SetClock(func() time.Time { return at })
		job := createJob(t, store, fmt.Sprintf("api:%d", index))
		createdIDs = append(createdIDs, job.ID)
	}

	// Default call stays backward compatible at 200 jobs while reporting total and has_more.
	firstDefault, err := store.ListJobsPage(t.Context(), JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(firstDefault.Jobs) != DefaultJobLimit || firstDefault.Total != totalJobs || firstDefault.Limit != DefaultJobLimit || firstDefault.Offset != 0 || !firstDefault.HasMore {
		t.Fatalf("default page = len=%d total=%d limit=%d offset=%d has_more=%v", len(firstDefault.Jobs), firstDefault.Total, firstDefault.Limit, firstDefault.Offset, firstDefault.HasMore)
	}

	// Walk every job 50 at a time and verify we reach past the 200-job mark cleanly.
	seen := make([]string, 0, totalJobs)
	for offset := 0; offset < totalJobs; offset += 50 {
		page, err := store.ListJobsPage(t.Context(), JobFilter{Limit: 50, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		wantHasMore := offset+len(page.Jobs) < totalJobs
		if page.Total != totalJobs || page.Offset != offset || page.Limit != 50 || page.HasMore != wantHasMore {
			t.Fatalf("offset %d: total=%d limit=%d offset=%d has_more=%v (want %v)", offset, page.Total, page.Limit, page.Offset, page.HasMore, wantHasMore)
		}
		for _, job := range page.Jobs {
			seen = append(seen, job.ID)
		}
	}
	if len(seen) != totalJobs {
		t.Fatalf("seen = %d, want %d", len(seen), totalJobs)
	}
	// Newest created first.
	for i := range totalJobs {
		want := createdIDs[totalJobs-1-i]
		if seen[i] != want {
			t.Fatalf("position %d = %s, want %s", i, seen[i], want)
		}
	}

	// Past the end returns an empty slice, not nil.
	empty, err := store.ListJobsPage(t.Context(), JobFilter{Limit: 50, Offset: totalJobs + 10})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Jobs == nil || len(empty.Jobs) != 0 || empty.HasMore || empty.Total != totalJobs {
		t.Fatalf("empty page = %+v", empty)
	}
}

func TestListJobsPageFiltersStatesCountsAndSources(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	step := 0
	nextTime := func() time.Time {
		step++
		return start.Add(time.Duration(step) * time.Minute)
	}
	store.SetClock(nextTime)

	newFrom := func(origin, key string) Job {
		t.Helper()
		job, _, err := store.CreateJob(t.Context(), NewJob{
			Source:    origin,
			Origin:    origin,
			Repo:      "owner/repo",
			Title:     key,
			Body:      "Do work",
			Agent:     "default",
			CreatedBy: "alice",
			SourceKey: key,
		})
		if err != nil {
			t.Fatal(err)
		}
		return job
	}

	runningJob := newFrom("linear", "linear:1")
	if _, err := store.QueueRun(t.Context(), runningJob.ID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	if claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, start.Add(time.Hour), func(_ runstore.Run, cand Job) bool { return cand.ID == runningJob.ID }, nil); err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	queuedJob := newFrom("linear", "linear:2")
	prReadyJob := newFrom("linear", "linear:3")
	if _, _, err := store.Apply(t.Context(), prReadyJob.ID, jobstest.EndedAsPR(jobs.PRReady, 7)); err != nil {
		t.Fatal(err)
	}
	doneJob := newFrom("api", "api:1")
	if _, _, err := store.Apply(t.Context(), doneJob.ID, moveTo(jobs.Done)); err != nil {
		t.Fatal(err)
	}
	failedJob := newFrom("web", "web:1")
	if _, _, err := store.Apply(t.Context(), failedJob.ID, moveTo(jobs.Failed)); err != nil {
		t.Fatal(err)
	}
	cancelledJob := newFrom("web", "web:2")
	if _, err := store.Cancel(t.Context(), cancelledJob.ID, "alice"); err != nil {
		t.Fatal(err)
	}

	// Synthetic "running" and "queued" state filters distinguish active working jobs.
	runningPage, err := store.ListJobsPage(t.Context(), JobFilter{States: []string{"running"}})
	if err != nil || len(runningPage.Jobs) != 1 || runningPage.Jobs[0].ID != runningJob.ID || runningPage.Total != 1 {
		t.Fatalf("runningPage = %+v, err = %v", runningPage, err)
	}
	queuedPage, err := store.ListJobsPage(t.Context(), JobFilter{States: []string{"queued"}})
	if err != nil || len(queuedPage.Jobs) != 1 || queuedPage.Jobs[0].ID != queuedJob.ID || queuedPage.Total != 1 {
		t.Fatalf("queuedPage = %+v, err = %v", queuedPage, err)
	}

	// Multi-state filter done + pr_ready matches both done jobs and still reports full counts and sources.
	donePage, err := store.ListJobsPage(t.Context(), JobFilter{States: []string{string(jobs.Done), string(jobs.PRReady)}, Limit: 1, Offset: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(donePage.Jobs) != 1 || donePage.Total != 2 || !donePage.HasMore {
		t.Fatalf("donePage = %+v", donePage)
	}
	wantCounts := FilterCounts{Queued: 1, Running: 1, Done: 2, Failed: 1, NeedsPerson: 1, Cancelled: 1}
	if donePage.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", donePage.Counts, wantCounts)
	}
	if len(donePage.Sources) != 3 || donePage.Sources[0] != "api" || donePage.Sources[1] != "linear" || donePage.Sources[2] != "web" {
		t.Fatalf("sources = %v", donePage.Sources)
	}

	// Filtering by source scopes counts to that source, while sources keeps every available source.
	linearPage, err := store.ListJobsPage(t.Context(), JobFilter{Source: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	wantLinearCounts := FilterCounts{Queued: 1, Running: 1, Done: 1, NeedsPerson: 1}
	if linearPage.Total != 3 || linearPage.Counts != wantLinearCounts || len(linearPage.Sources) != 3 {
		t.Fatalf("linearPage = total=%d counts=%+v sources=%v", linearPage.Total, linearPage.Counts, linearPage.Sources)
	}
}

func TestListBoardJobsCapsDoneTo20AndKeepsActiveUncapped(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	advance := func() time.Time {
		tick++
		return start.Add(time.Duration(tick) * time.Minute)
	}
	store.SetClock(advance)

	// Create 22 active jobs FIRST (older than all finished jobs) plus 2 in-review
	// (pr_ready) jobs to prove neither queued/running nor in-review jobs are dropped
	// when finished jobs exceed 20.
	activeIDs := map[string]bool{}
	for i := range 22 {
		job := createJob(t, store, fmt.Sprintf("api:active:%d", i))
		activeIDs[job.ID] = true
	}
	reviewIDs := map[string]bool{}
	for i := range 2 {
		job := createJob(t, store, fmt.Sprintf("api:review:%d", i))
		if _, _, err := store.Apply(t.Context(), job.ID, moveTo(jobs.PRReady)); err != nil {
			t.Fatal(err)
		}
		reviewIDs[job.ID] = true
	}

	// Create 25 finished jobs afterward.
	finished := make([]Job, 0, 25)
	for i := range 25 {
		job := createJob(t, store, fmt.Sprintf("api:done:%d", i))
		state := jobs.Done
		if i%3 == 1 {
			state = jobs.Failed
		} else if i%3 == 2 {
			state = jobs.Cancelled
		}
		if _, _, err := store.Apply(t.Context(), job.ID, moveTo(state)); err != nil {
			t.Fatal(err)
		}
		finished = append(finished, job)
	}

	page, err := store.ListBoardJobs(t.Context(), JobFilter{}, DefaultBoardDoneLimit)
	if err != nil {
		t.Fatal(err)
	}
	if page.DoneTotal == nil || *page.DoneTotal != 25 || page.DoneLimit == nil || *page.DoneLimit != 20 || !page.HasMore {
		t.Fatalf("done metadata = total=%v limit=%v has_more=%v", page.DoneTotal, page.DoneLimit, page.HasMore)
	}
	if page.Total != 49 || len(page.Jobs) != 44 {
		t.Fatalf("total=%d len=%d, want total=49 len=44 (22 active + 2 review + 20 done)", page.Total, len(page.Jobs))
	}

	gotActive := 0
	gotReview := 0
	gotDone := make([]string, 0, 20)
	for _, job := range page.Jobs {
		if job.State == jobs.Working {
			if !activeIDs[job.ID] {
				t.Fatalf("unexpected active job %s", job.ID)
			}
			gotActive++
		} else if job.State == jobs.PRReady {
			if !reviewIDs[job.ID] {
				t.Fatalf("unexpected review job %s", job.ID)
			}
			gotReview++
		} else {
			gotDone = append(gotDone, job.ID)
		}
	}
	if gotActive != 22 || gotReview != 2 {
		t.Fatalf("active=%d review=%d, want 22 and 2", gotActive, gotReview)
	}
	if len(gotDone) != 20 {
		t.Fatalf("done count = %d, want 20", len(gotDone))
	}
	// The 20 done jobs are the most recently updated ones, newest first.
	for i := range 20 {
		want := finished[24-i].ID
		if gotDone[i] != want {
			t.Fatalf("done[%d] = %s, want %s", i, gotDone[i], want)
		}
	}
}
