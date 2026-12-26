package jobstore

import (
	"fmt"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/jobstest"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

func TestListJobsLimitsToTheNewest(t *testing.T) {
	store := openStore(t)
	for index := range maxListedJobs + 2 {
		createJob(t, store, fmt.Sprintf("api:%d", index))
	}
	listed, err := store.ListJobs(t.Context(), record.JobFilter{})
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
	listed, err := store.ListJobs(t.Context(), record.JobFilter{})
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

	firstDefault, err := store.ListJobsPage(t.Context(), record.JobFilter{}, jobs.EveryRepo())
	if err != nil {
		t.Fatal(err)
	}
	if len(firstDefault.Jobs) != record.DefaultJobLimit || firstDefault.Total != totalJobs || firstDefault.Limit != record.DefaultJobLimit || firstDefault.Offset != 0 || !firstDefault.HasMore {
		t.Fatalf("default page = len=%d total=%d limit=%d offset=%d has_more=%v", len(firstDefault.Jobs), firstDefault.Total, firstDefault.Limit, firstDefault.Offset, firstDefault.HasMore)
	}

	seen := make([]string, 0, totalJobs)
	for offset := 0; offset < totalJobs; offset += 50 {
		page, err := store.ListJobsPage(t.Context(), record.JobFilter{Limit: 50, Offset: offset}, jobs.EveryRepo())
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
	for i := range totalJobs {
		want := createdIDs[totalJobs-1-i]
		if seen[i] != want {
			t.Fatalf("position %d = %s, want %s", i, seen[i], want)
		}
	}

	empty, err := store.ListJobsPage(t.Context(), record.JobFilter{Limit: 50, Offset: totalJobs + 10}, jobs.EveryRepo())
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

	newFrom := func(origin, key string) record.Job {
		t.Helper()
		job, _, err := store.CreateJob(t.Context(), record.NewJob{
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
	if claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, start.Add(time.Hour), func(_ record.Run, cand record.Job) bool { return cand.ID == runningJob.ID }, nil); err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	queuedJob := newFrom("linear", "linear:2")
	prReadyJob := newFrom("linear", "linear:3")
	if _, _, err := store.apply(t.Context(), prReadyJob.ID, jobstest.EndedAsPR(jobs.PRReady, 7)); err != nil {
		t.Fatal(err)
	}
	doneJob := newFrom("api", "api:1")
	if _, _, err := store.apply(t.Context(), doneJob.ID, moveTo(jobs.Done)); err != nil {
		t.Fatal(err)
	}
	failedJob := newFrom("web", "web:1")
	if _, _, err := store.apply(t.Context(), failedJob.ID, moveTo(jobs.Failed)); err != nil {
		t.Fatal(err)
	}
	cancelledJob := newFrom("web", "web:2")
	if _, err := store.Cancel(t.Context(), cancelledJob.ID, "alice"); err != nil {
		t.Fatal(err)
	}

	runningPage, err := store.ListJobsPage(t.Context(), record.JobFilter{States: []string{"running"}}, jobs.EveryRepo())
	if err != nil || len(runningPage.Jobs) != 1 || runningPage.Jobs[0].ID != runningJob.ID || runningPage.Total != 1 {
		t.Fatalf("runningPage = %+v, err = %v", runningPage, err)
	}
	queuedPage, err := store.ListJobsPage(t.Context(), record.JobFilter{States: []string{"queued"}}, jobs.EveryRepo())
	if err != nil || len(queuedPage.Jobs) != 1 || queuedPage.Jobs[0].ID != queuedJob.ID || queuedPage.Total != 1 {
		t.Fatalf("queuedPage = %+v, err = %v", queuedPage, err)
	}

	donePage, err := store.ListJobsPage(t.Context(), record.JobFilter{States: []string{string(jobs.Done), string(jobs.PRReady)}, Limit: 1, Offset: 0}, jobs.EveryRepo())
	if err != nil {
		t.Fatal(err)
	}
	if len(donePage.Jobs) != 1 || donePage.Total != 2 || !donePage.HasMore {
		t.Fatalf("donePage = %+v", donePage)
	}
	wantCounts := record.FilterCounts{Queued: 1, Running: 1, Done: 2, Failed: 1, NeedsPerson: 1, Cancelled: 1}
	if donePage.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", donePage.Counts, wantCounts)
	}
	if len(donePage.Sources) != 3 || donePage.Sources[0] != "api" || donePage.Sources[1] != "linear" || donePage.Sources[2] != "web" {
		t.Fatalf("sources = %v", donePage.Sources)
	}

	linearPage, err := store.ListJobsPage(t.Context(), record.JobFilter{Source: "linear"}, jobs.EveryRepo())
	if err != nil {
		t.Fatal(err)
	}
	wantLinearCounts := record.FilterCounts{Queued: 1, Running: 1, Done: 1, NeedsPerson: 1}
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

	activeIDs := map[string]bool{}
	for i := range 22 {
		job := createJob(t, store, fmt.Sprintf("api:active:%d", i))
		activeIDs[job.ID] = true
	}
	reviewIDs := map[string]bool{}
	for i := range 2 {
		job := createJob(t, store, fmt.Sprintf("api:review:%d", i))
		if _, _, err := store.apply(t.Context(), job.ID, moveTo(jobs.PRReady)); err != nil {
			t.Fatal(err)
		}
		reviewIDs[job.ID] = true
	}

	finished := make([]record.Job, 0, 25)
	for i := range 25 {
		job := createJob(t, store, fmt.Sprintf("api:done:%d", i))
		state := jobs.Done
		if i%3 == 1 {
			state = jobs.Failed
		} else if i%3 == 2 {
			state = jobs.Cancelled
		}
		if _, _, err := store.apply(t.Context(), job.ID, moveTo(state)); err != nil {
			t.Fatal(err)
		}
		finished = append(finished, job)
	}

	page, err := store.ListBoardJobs(t.Context(), record.JobFilter{}, jobs.EveryRepo(), record.DefaultBoardDoneLimit)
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
	for i := range 20 {
		want := finished[24-i].ID
		if gotDone[i] != want {
			t.Fatalf("done[%d] = %s, want %s", i, gotDone[i], want)
		}
	}
}

func TestTheCountOfJobsThatNeedAPersonLeavesOutThoseThatWaitForChecks(t *testing.T) {
	store := openStore(t)
	start := func(repo, origin, name string) record.Job {
		t.Helper()
		work := request(repo + ":" + name)
		work.Repo, work.Origin = repo, origin
		job, _, err := store.CreateJob(t.Context(), work)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	number := 0
	end := func(repo, origin, name string, event jobs.Event) {
		t.Helper()
		if _, ok, err := store.apply(t.Context(), start(repo, origin, name).ID, event); err != nil || !ok {
			t.Fatalf("%s: apply = %v, %v", name, ok, err)
		}
	}
	shipped := func(repo, origin, name, watch string) {
		t.Helper()
		number++
		end(repo, origin, name, jobstest.RunEnd{State: jobs.PRReady, PRNumber: number, Shipping: watch}.Ended())
	}
	const open, secret = "owner/repo", "owner/secret"
	start(open, "web", "queued")
	end(open, "web", "waiting", moveTo(jobs.Waiting))
	end(open, "web", "done", moveTo(jobs.Done))
	end(open, "web", "failed", moveTo(jobs.Failed))
	end(open, "web", "cancelled", moveTo(jobs.Cancelled))
	shipped(open, "web", "waits for its checks", `{"head":"abc"}`)
	shipped(open, "web", "waits, with no field set", `{}`)
	shipped(open, "web", "held for a person", `{"head":"abc","hold":"A person decides"}`)
	shipped(open, "web", "not watched", "")
	shipped(open, "web", "has a watch that is not valid", `{"head":1}`)
	shipped(open, "web", "has a watch that is not JSON", "watch")
	end(secret, "linear", "waiting", moveTo(jobs.Waiting))
	shipped(secret, "linear", "waits for its checks", `{"head":"abc"}`)
	shipped(secret, "linear", "held for a person", `{"hold":"A person decides"}`)

	inOpen := record.FilterCounts{Queued: 1, Waiting: 1, Done: 7, Failed: 1, Cancelled: 1, NeedsPerson: 5}
	inSecret := record.FilterCounts{Waiting: 1, Done: 2, NeedsPerson: 2}
	inBoth := record.FilterCounts{Queued: 1, Waiting: 2, Done: 9, Failed: 1, Cancelled: 1, NeedsPerson: 7}
	for _, test := range []struct {
		name     string
		filter   record.JobFilter
		readable jobs.Repos
		want     record.FilterCounts
	}{
		{"every repository", record.JobFilter{}, jobs.EveryRepo(), inBoth},
		{"a small page", record.JobFilter{Limit: 1, Offset: 2}, jobs.EveryRepo(), inBoth},
		{"a page after the last job", record.JobFilter{Limit: 5, Offset: 100}, jobs.EveryRepo(), inBoth},
		{"a filter by state, which the counts ignore", record.JobFilter{States: []string{string(jobs.Done)}}, jobs.EveryRepo(), inBoth},
		{"a filter by repository", record.JobFilter{Repo: open}, jobs.EveryRepo(), inOpen},
		{"a filter by source", record.JobFilter{Source: "linear"}, jobs.EveryRepo(), inSecret},
		{"a source with no job", record.JobFilter{Source: "jira"}, jobs.EveryRepo(), record.FilterCounts{}},
		{"only one repository readable", record.JobFilter{}, jobs.OnlyRepos(open), inOpen},
		{"a filter by a repository that is not readable", record.JobFilter{Repo: secret}, jobs.OnlyRepos(open), record.FilterCounts{}},
		{"a source that is only in a repository that is not readable", record.JobFilter{Source: "linear"}, jobs.OnlyRepos(open), record.FilterCounts{}},
		{"no repository readable", record.JobFilter{}, jobs.Repos{}, record.FilterCounts{}},
	} {
		list, err := store.ListJobsPage(t.Context(), test.filter, test.readable)
		if err != nil {
			t.Fatal(err)
		}
		if list.Counts != test.want {
			t.Errorf("%s: the list counts %+v, want %+v", test.name, list.Counts, test.want)
		}
		board, err := store.ListBoardJobs(t.Context(), test.filter, test.readable, 1)
		if err != nil {
			t.Fatal(err)
		}
		if board.Counts != test.want {
			t.Errorf("%s: the board counts %+v, want %+v", test.name, board.Counts, test.want)
		}
	}
}

func TestTheListAndTheBoardFindJobsByTheStartOfTheID(t *testing.T) {
	store := openStore(t)
	active, finished := createJob(t, store, "api:active"), createJob(t, store, "api:finished")
	if _, err := store.Cancel(t.Context(), finished.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	for _, job := range []record.Job{active, finished} {
		for _, name := range []string{job.ID, job.Branch()} {
			if named, err := jobs.IDPrefixOf(name); err != nil || string(named) != job.ID || !named.IsWhole() {
				t.Errorf("%s names %q (%v), want the whole ID of the job", name, named, err)
			}
		}
		prefix, err := jobs.ParseIDPrefix(job.ID[:12])
		if err != nil {
			t.Fatal(err)
		}
		for _, sort := range []string{"created", "updated"} {
			page, err := store.ListJobsPage(t.Context(), record.JobFilter{IDPrefix: prefix, Sort: sort}, jobs.EveryRepo())
			if err != nil || page.Total != 1 || len(page.Jobs) != 1 || page.Jobs[0].ID != job.ID {
				t.Errorf("sorted by %s, %s finds %+v (%v), want only %s", sort, prefix, page.Jobs, err, job.ID)
			}
			if page.Counts.Queued != 1 || page.Counts.Cancelled != 1 {
				t.Errorf("the counts are %+v, want both jobs", page.Counts)
			}
		}
		board, err := store.ListBoardJobs(t.Context(), record.JobFilter{IDPrefix: prefix}, jobs.EveryRepo(), 0)
		if err != nil || board.Total != 1 || len(board.Jobs) != 1 || board.Jobs[0].ID != job.ID {
			t.Errorf("the board finds %+v (%v) for %s, want only %s", board.Jobs, err, prefix, job.ID)
		}
		if hidden, err := store.ListJobsPage(t.Context(), record.JobFilter{IDPrefix: prefix}, jobs.OnlyRepos("owner/other")); err != nil || hidden.Total != 0 || len(hidden.Jobs) != 0 {
			t.Errorf("%s finds %+v (%v) in another repository, want nothing", prefix, hidden.Jobs, err)
		}
	}
}
