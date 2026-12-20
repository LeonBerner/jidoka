package insights

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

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

func (f fixture) SetClock(now func() time.Time) {
	f.Store.SetClock(now)
	f.insights.SetClock(now)
}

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

// mergeBy merges the pull request of a job that waits for a person, as who
// did. who can be Jidoka after the checks passed, when the job's run handed
// the pull request over with a shipping watch. who can also be a person from
// the web app, or the forge alone. Jidoka sees a merge of the other two
// afterwards, as on the forge.
func mergeBy(t *testing.T, store fixture, job jobstore.Job, who jobs.MergedBy, at time.Time) {
	t.Helper()
	ctx := t.Context()
	switch who {
	case jobs.MergedByPerson:
		if _, err := store.RecordMerge(ctx, job.ID, "alice", "u-alice", "alice", openJob(t, store, job.ID).PRNumber, "abc123"); err != nil {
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
