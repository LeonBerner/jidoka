package insights

import (
	"fmt"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestStatsCountHowOftenPeopleAgreedWithTheMergeGate(t *testing.T) {
	store := openStore(t)
	today := time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC)
	clock := today
	store.SetClock(func() time.Time { return clock })
	judged := func(key, repo string, verdict jobs.MergeGate) jobstore.Job {
		t.Helper()
		job, _, err := store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", SourceKey: key, Repo: repo, Title: key, Body: key, Agent: "default", CreatedBy: "ana"})
		if err != nil {
			t.Fatal(err)
		}
		runTo(t, store, job, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7, PROpenedAt: &clock, MergeGate: &verdict})
		listed, err := store.Job(t.Context(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		return listed
	}
	seen := func(job jobstore.Job, state jobs.PRState, people *int) {
		t.Helper()
		if _, same, err := store.SetPRState(t.Context(), job, jobstore.PRUpdate{Number: 7, State: state, At: clock, PeopleCommits: people}); err != nil || !same {
			t.Fatalf("same = %v, err = %v", same, err)
		}
	}
	allows, holds := jobs.MergeGate{Decision: "approve", Risk: "low"}, jobs.MergeGate{Decision: "human_review", Risk: "high"}

	clock = today.AddDate(0, 0, -20)
	seen(judged("old", "owner/api", allows), jobs.PRClosed, nil)
	clock = today
	seen(judged("merged", "owner/api", allows), jobs.PRMerged, new(0))
	seen(judged("changed", "owner/api", allows), jobs.PRMerged, new(2))
	seen(judged("unknown", "owner/api", allows), jobs.PRMerged, nil)
	judged("open", "owner/api", allows)
	seen(judged("held", "owner/web", holds), jobs.PRMerged, new(0))

	for _, test := range []struct {
		days     int
		api, web Agreement
	}{
		{7, Agreement{Agreed: 1, TooLoose: 1}, Agreement{TooStrict: 1}},
		{30, Agreement{Agreed: 1, TooLoose: 2}, Agreement{TooStrict: 1}},
	} {
		stats, err := store.insights.Stats(t.Context(), test.days, "", jobs.EveryRepo())
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]Agreement{}
		for _, group := range stats.Repos {
			got[group.Name] = group.Agreement
		}
		if got["owner/api"] != test.api || got["owner/web"] != test.web {
			t.Errorf("over %d days agreement = %+v, want owner/api %+v and owner/web %+v", test.days, got, test.api, test.web)
		}
		all := Agreement{Agreed: test.api.Agreed, TooLoose: test.api.TooLoose, TooStrict: test.web.TooStrict}
		if stats.MergeGate.Agreement != all {
			t.Errorf("over %d days all of it = %+v, want %+v", test.days, stats.MergeGate.Agreement, all)
		}
	}
}

func TestStatsCountAVerdictThatHoldsTheMergeAsHeld(t *testing.T) {
	store := openStore(t)
	opened := time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return opened })
	for i, verdict := range []jobs.MergeGate{
		{Decision: "approve", Risk: "low"},
		{Decision: "Approve", Risk: "low"},
		{Decision: "approve", Risk: "LOW"},
	} {
		key := fmt.Sprintf("verdict-%d", i)
		job, _, err := store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", SourceKey: key, Repo: "owner/api", Title: key, Body: key, Agent: "default", CreatedBy: "ana"})
		if err != nil {
			t.Fatal(err)
		}
		runTo(t, store, job, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 7 + i, PROpenedAt: &opened, MergeGate: &verdict})
	}
	stats, err := store.insights.Stats(t.Context(), 7, "", jobs.EveryRepo())
	if err != nil {
		t.Fatal(err)
	}
	if want := (StatsMergeGate{Evaluated: 3, Approved: 1, HeldPolicy: 2, LowRisk: 2}); stats.MergeGate != want {
		t.Fatalf("merge gate = %+v, want %+v", stats.MergeGate, want)
	}
}
