package insights

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// fixture is a database with the jobs store over it, and the insights that
// measure it. A test makes jobs and runs through the store and reads the
// figures from insights.
type fixture struct {
	*jobstore.Store
	insights *Insights
	db       *database.DB
}

// openStore opens a fresh database: PostgreSQL when TEST_POSTGRES_URL is set,
// and SQLite otherwise.
func openStore(t *testing.T) fixture {
	t.Helper()
	db := databasetest.Open(t)
	runs := runstore.New(db)
	store := jobstore.New(db, runs)
	return fixture{Store: store, insights: New(store, runs), db: db}
}

// SetClock sets the clock of the jobs, their runs and the insights alike.
func (f fixture) SetClock(now func() time.Time) {
	f.Store.SetClock(now)
	f.insights.SetClock(now)
}

// q runs the SQL a test uses to set up or check a table directly.
func (f fixture) q() databasetest.Querier { return databasetest.SQL(f.db) }

func request(key string) jobstore.NewJob {
	return jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "Do the work", Agent: "default", CreatedBy: "alice", SourceKey: key}
}

func createJob(t *testing.T, store fixture, key string) jobstore.Job {
	t.Helper()
	job, created, err := store.CreateJob(t.Context(), request(key))
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

// endedAs is the end of a run that takes its job to state.
func endedAs(state jobs.State) jobs.RunEnded {
	return endedAsPR(state, 0)
}

// endedAsPR is endedAs for a job whose run opened pull request number.
func endedAsPR(state jobs.State, number int) jobs.RunEnded {
	report := func(outcome string) *runnerv1.Report { return &runnerv1.Report{Outcome: outcome, Summary: "ended"} }
	switch state {
	case jobs.Working:
		return jobs.RunEnded{Status: runs.Interrupted, PR: prFor(number)}
	case jobs.Waiting:
		return jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: "approve"}, PR: prFor(number)}
	case jobs.PRReady:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomePRReady), PR: &jobs.PR{Number: number}}
	case jobs.Done:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomeNoChange), PR: prFor(number)}
	case jobs.Failed:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomeFailed), PR: prFor(number)}
	}
	panic("a run cannot end a job " + string(state))
}

func prFor(number int) *jobs.PR {
	if number == 0 {
		return nil
	}
	return &jobs.PR{Number: number}
}

// runEnd is a run's end described by what it leaves its job: the state, and
// the pull request it opened, merged and had judged.
type runEnd struct {
	State                jobs.State
	PRNumber             int
	PROpenedAt, MergedAt *time.Time
	Reviews              *jobs.Reviews
	MergeGate            *jobs.MergeGate
	Shipping             string
	// Message is what a failed run says.
	Message string
}

func (e runEnd) ended() jobs.RunEnded {
	ended := endedAsPR(e.State, e.PRNumber)
	if pr := ended.PR; pr != nil {
		if e.PROpenedAt != nil {
			pr.OpenedAt = *e.PROpenedAt
		}
		if e.MergedAt != nil {
			pr.Merged, pr.ChangedAt = true, *e.MergedAt
			ended.Reviews = e.Reviews
		} else if e.State == jobs.Done {
			pr.Closed = true
		}
	}
	if e.Message != "" {
		ended.Report.Summary = e.Message
	}
	if e.MergeGate != nil || e.Shipping != "" {
		ended.Handover = &jobs.Handover{Watch: e.Shipping, MergeGate: e.MergeGate}
	}
	return ended
}

// mergeBy merges the pull request of a job that waits for a person, as who
// did: Jidoka after the checks passed (the job's run handed it over with a
// shipping watch), a person from the web app, or the forge
// alone. Jidoka sees a merge of the other two afterwards, as on the forge.
func mergeBy(t *testing.T, store fixture, job jobstore.Job, who jobs.MergedBy, at time.Time) {
	t.Helper()
	ctx := t.Context()
	switch who {
	case jobs.MergedByPerson:
		if _, err := store.RecordMerge(ctx, job.ID, "alice", "u-alice", openJob(t, store, job.ID).PRNumber, "abc123"); err != nil {
			t.Fatal(err)
		}
	case jobs.MergedByJidoka:
		listed := openJob(t, store, job.ID)
		if _, taken, err := store.SetShipping(ctx, listed, jobstore.Shipped{Merged: true, At: at}); err != nil || !taken {
			t.Fatalf("Jidoka's merge taken = %v, err = %v", taken, err)
		}
		return
	}
	listed := openJob(t, store, job.ID)
	if _, _, err := store.SetPRState(ctx, listed, jobstore.PRUpdate{Number: listed.PRNumber, State: jobs.PRMerged, At: at, Reviews: &jobs.Reviews{}}); err != nil {
		t.Fatal(err)
	}
}

// openJob is a job as the pull request watcher lists it.
func openJob(t *testing.T, store fixture, id string) jobstore.Job {
	t.Helper()
	listed, err := store.JobsWithOpenPRs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range listed {
		if job.ID == id {
			return job
		}
	}
	t.Fatalf("job %s has no open pull request", id)
	return jobstore.Job{}
}
