package jobstore

import (
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func factIDs(facts []Facts) []string {
	ids := make([]string, 0, len(facts))
	for _, job := range facts {
		ids = append(ids, job.ID)
	}
	return ids
}

func TestMovedSinceListsTheJobsThatMovedInTheWindow(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return at })

	old := createJob(t, store, "api:old")
	scheduled, _, err := store.CreateJob(ctx, NewJob{Source: "schedule:nightly", Repo: "other/repo", Title: "T", Body: "B", Agent: "coding", CreatedBy: "schedule", SourceKey: "schedule:nightly:1"})
	if err != nil {
		t.Fatal(err)
	}
	at = at.AddDate(0, 0, 9)
	since := at
	recent := createJob(t, store, "api:recent")

	moved, err := store.MovedSince(ctx, since, jobs.EveryRepo())
	if err != nil || !slices.Equal(factIDs(moved), []string{recent.ID}) {
		t.Fatalf("moved since the day recent was created = %v, err = %v", factIDs(moved), err)
	}
	if later, err := store.MovedSince(ctx, since.Add(time.Nanosecond), jobs.EveryRepo()); err != nil || len(later) != 0 {
		t.Fatalf("moved after it = %v, err = %v", factIDs(later), err)
	}

	// A job changing counts as moving, whenever it was created.
	at = at.AddDate(0, 0, 1)
	if _, err := store.Reply(ctx, old.ID, "alice", "", []jobs.Comment{{Body: "again"}}); err != nil {
		t.Fatal(err)
	}
	moved, err = store.MovedSince(ctx, since.Add(time.Nanosecond), jobs.EveryRepo())
	if err != nil || !slices.Equal(factIDs(moved), []string{old.ID}) {
		t.Fatalf("moved after the old job changed = %v, err = %v", factIDs(moved), err)
	}

	all, err := store.MovedSince(ctx, time.Time{}, jobs.EveryRepo())
	if err != nil || !slices.Equal(factIDs(all), []string{old.ID, scheduled.ID, recent.ID}) {
		t.Fatalf("moved since ever = %v, err = %v, want the jobs in the order they were made", factIDs(all), err)
	}
	if all[1].Repo != "other/repo" || all[1].Pipeline != "coding" || all[1].Origin != OriginSchedule || !all[1].Automation || all[1].State != jobs.Working || !all[1].CreatedAt.Equal(time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)) || all[0].Automation {
		t.Fatalf("facts = %+v", all[1])
	}
	if other, err := store.MovedSince(ctx, time.Time{}, jobs.OnlyRepos("other/repo")); err != nil || !slices.Equal(factIDs(other), []string{scheduled.ID}) {
		t.Fatalf("moved in other/repo = %v, err = %v", factIDs(other), err)
	}
}

func TestMergedSinceAndFactsOfReadTheMergeAndWhoWasNeeded(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return at })

	merged := createJob(t, store, "api:merged")
	open := createJob(t, store, "api:open")
	opened, reviewed, mergedAt := at.Add(time.Hour), at.Add(2*time.Hour), at.Add(3*time.Hour)
	if _, _, err := store.Apply(ctx, merged.ID, jobstest.RunEnd{State: jobs.Done, PRNumber: 7, PROpenedAt: &opened, MergedAt: &mergedAt, Reviews: &jobs.Reviews{Count: 2, First: &reviewed}}.Ended()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply(ctx, open.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 8, PROpenedAt: &opened}.Ended()); err != nil {
		t.Fatal(err)
	}

	landed, err := store.MergedSince(ctx, time.Time{}, jobs.EveryRepo())
	if err != nil || !slices.Equal(factIDs(landed), []string{merged.ID}) {
		t.Fatalf("merged = %v, err = %v", factIDs(landed), err)
	}
	facts := landed[0]
	if facts.MergedAt == nil || !facts.MergedAt.Equal(mergedAt) || facts.PROpenedAt == nil || !facts.PROpenedAt.Equal(opened) || facts.FirstReviewAt == nil || !facts.FirstReviewAt.Equal(reviewed) || facts.HumanReviews != 2 || facts.PRState != jobs.PRMerged {
		t.Fatalf("facts = %+v", facts)
	}
	if later, err := store.MergedSince(ctx, mergedAt.Add(time.Nanosecond), jobs.EveryRepo()); err != nil || len(later) != 0 {
		t.Fatalf("merged after the merge = %v, err = %v", factIDs(later), err)
	}
	if at, err := store.MergedSince(ctx, mergedAt, jobs.OnlyRepos("owner/repo")); err != nil || len(at) != 1 {
		t.Fatalf("merged at the merge = %v, err = %v", factIDs(at), err)
	}
	if other, err := store.MergedSince(ctx, time.Time{}, jobs.OnlyRepos("other/repo")); err != nil || len(other) != 0 {
		t.Fatalf("merged in other/repo = %v, err = %v", factIDs(other), err)
	}

	found, err := store.FactsOf(ctx, []string{open.ID, "j_missing", merged.ID}, jobs.EveryRepo())
	if err != nil || !slices.Equal(factIDs(found), []string{merged.ID, open.ID}) || found[1].MergedAt != nil || found[1].HumanReviews != 0 {
		t.Fatalf("facts of = %+v, err = %v, want the jobs that exist, in the order they were made", found, err)
	}
	if other, err := store.FactsOf(ctx, []string{open.ID, merged.ID}, jobs.OnlyRepos("other/repo")); err != nil || len(other) != 0 {
		t.Fatalf("facts of in other/repo = %+v, err = %v", other, err)
	}
	if none, err := store.FactsOf(ctx, nil, jobs.EveryRepo()); err != nil || len(none) != 0 {
		t.Fatalf("facts of no jobs = %+v, err = %v", none, err)
	}
}

func TestReposListsEachRepositoryOnceInOrder(t *testing.T) {
	store := openStore(t)
	for i, repo := range []string{"owner/b", "owner/a", "owner/b"} {
		job := request("api:" + string(rune('a'+i)))
		job.Repo = repo
		if _, _, err := store.CreateJob(t.Context(), job); err != nil {
			t.Fatal(err)
		}
	}
	if repos, err := store.Repos(t.Context()); err != nil || !slices.Equal(repos, []string{"owner/a", "owner/b"}) {
		t.Fatalf("repos = %v, err = %v", repos, err)
	}
}

func TestTouchesOfAndFeedbackRoundsReadThePeopleAJobNeeded(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return at })

	needy := createJob(t, store, "api:needy")
	quiet := createJob(t, store, "api:quiet")
	// Two replies taken in by one run are one round of feedback, and two touches.
	start := at
	for _, body := range []string{"first", "second"} {
		if _, err := store.Reply(ctx, needy.ID, "alice", "", []jobs.Comment{{Body: body}}); err != nil {
			t.Fatal(err)
		}
	}
	finishJob(t, store, needy, runs.Succeeded, jobs.Failed)
	at = at.Add(time.Hour)
	if _, err := store.Rerun(ctx, needy.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	finishJob(t, store, needy, runs.Succeeded, jobs.Failed)
	at = at.Add(time.Hour)
	if _, err := store.Reply(ctx, needy.ID, "alice", "", []jobs.Comment{{Body: "Try again."}}); err != nil {
		t.Fatal(err)
	}
	finishJob(t, store, needy, runs.Succeeded, jobs.Failed)

	touches, err := store.TouchesOf(ctx, []string{needy.ID, quiet.ID})
	if err != nil || len(touches) != 4 {
		t.Fatalf("touches = %+v, err = %v", touches, err)
	}
	slices.SortStableFunc(touches, func(a, b HumanTouch) int { return a.At.Compare(b.At) })
	want := []struct {
		kind jobs.Touch
		at   time.Time
	}{{jobs.TouchReply, start}, {jobs.TouchReply, start}, {jobs.TouchRerun, at.Add(-time.Hour)}, {jobs.TouchReply, at}}
	for i, touch := range touches {
		if touch.JobID != needy.ID || touch.Kind != want[i].kind || !touch.At.Equal(want[i].at) {
			t.Fatalf("touches = %+v", touches)
		}
	}
	rounds, err := store.FeedbackRounds(ctx, []string{needy.ID, quiet.ID})
	if err != nil || len(rounds) != 1 || rounds[needy.ID] != 3 {
		t.Fatalf("rounds = %v, err = %v, want 3 for the job that was given feedback before each of its runs", rounds, err)
	}
}
