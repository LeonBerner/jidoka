package jobstore

import (
	"bytes"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

var evalBase = strings.Repeat("c", 40)

func evalRequest(key, replayOf string, snapshot record.Snapshot) record.NewJob {
	job := request(key)
	job.Source, job.ReplayOf, job.Trial, job.Snapshot, job.BaseSHA = record.OriginEval, replayOf, 1, snapshot, evalBase
	return job
}

func TestAnEvalJobKeepsItsSnapshotAndBaseCommit(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	original := createJob(t, store, "original")
	body := []byte("candidate factory")
	job, created, err := store.CreateJob(t.Context(), evalRequest("eval:hash-1:"+original.ID, original.ID, saved.ForRun("hash-1", body)))
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if job.FactorySnapshot != "hash-1" || job.BaseSHA != evalBase || !job.Eval || job.Origin != record.OriginEval || job.ReplayOf != original.ID || job.Trial != 1 {
		t.Fatalf("eval job = %+v", job)
	}
	if stored, err := saved.Snapshot(t.Context(), "hash-1"); err != nil || !bytes.Equal(stored, body) {
		t.Fatalf("snapshot = %q, %v, want it stored with the job", stored, err)
	}
	var kept []string
	err = store.db.InTx(t.Context(), func(tx *sql.Tx) error {
		kept, err = store.SnapshotsInUse(t.Context(), tx)
		return err
	})
	if err != nil || !slices.Equal(kept, []string{"hash-1"}) {
		t.Fatalf("kept = %v, %v", kept, err)
	}
	listed, err := store.EvalJobs(t.Context(), "hash-1")
	if err != nil || len(listed) != 1 || listed[0].ID != job.ID {
		t.Fatalf("eval jobs = %+v, %v", listed, err)
	}
	if rows := deliveries(t, store, job.ID); len(rows) != 0 {
		t.Fatalf("an eval job owes %+v, want nothing", rows)
	}
	if listed[0].Trial != 1 {
		t.Fatalf("the eval job read back as trial %d, want 1", listed[0].Trial)
	}

	claim := claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, jobs.Failed)
	if rows := deliveries(t, store, job.ID); len(rows) != 0 {
		t.Fatalf("a failed eval job owes %+v, want nothing", rows)
	}
	claim = claimRun(t, store, original)
	completeRun(t, store, claim.Run.ID, jobs.Failed)
	if rows := deliveries(t, store, original.ID); len(rows) == 0 {
		t.Fatal("a failed job owes nothing, so this test proves nothing about eval jobs")
	}
}

func TestAPruneKeepsTheSnapshotAnEvalJobKeepsUntilTheJobIsGone(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	job, _, err := store.CreateJob(t.Context(), evalRequest("eval:prune", "j_replayed", saved.ForRun("hash-eval", []byte("x"))))
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * factory.SnapshotGrace)
	saved.SetClock(func() time.Time { return later })
	if deleted, err := saved.PruneSnapshots(t.Context(), ""); err != nil || deleted != 0 {
		t.Fatalf("pruned %d, %v, want the eval job's snapshot kept", deleted, err)
	}
	completeRun(t, store, claimRun(t, store, job).Run.ID, jobs.Failed)
	if err := store.DeleteJob(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	if deleted, err := saved.PruneSnapshots(t.Context(), ""); err != nil || deleted != 1 {
		t.Fatalf("pruned %d, %v, want the snapshot of the deleted job gone", deleted, err)
	}
}

func TestOnlyAnEvalJobKeepsASnapshot(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	withoutSnapshot := evalRequest("eval:none", "j_replayed", nil)
	if _, _, err := store.CreateJob(t.Context(), withoutSnapshot); err == nil {
		t.Fatal("an eval job without a snapshot was created")
	}
	notEval := request("api:snapshot")
	notEval.Snapshot = saved.ForRun("hash-2", []byte("x"))
	if _, _, err := store.CreateJob(t.Context(), notEval); err == nil {
		t.Fatal("a job that is not an eval job kept a snapshot")
	}
	replaysNothing := evalRequest("eval:nothing", "", saved.ForRun("hash-6", []byte("x")))
	if _, _, err := store.CreateJob(t.Context(), replaysNothing); err == nil {
		t.Fatal("an eval job that replays no job was created")
	}
	noTrial := evalRequest("eval:no-trial", "j_replayed", saved.ForRun("hash-7", []byte("x")))
	noTrial.Trial = 0
	if _, _, err := store.CreateJob(t.Context(), noTrial); err == nil {
		t.Fatal("an eval job that is no trial was created")
	}
	trialNotEval := request("api:trial")
	trialNotEval.Trial = 1
	if _, _, err := store.CreateJob(t.Context(), trialNotEval); err == nil {
		t.Fatal("a job that is not an eval job was made a trial")
	}
	withoutBase := evalRequest("eval:no-base", "j_replayed", saved.ForRun("hash-5", []byte("x")))
	withoutBase.BaseSHA = ""
	if _, _, err := store.CreateJob(t.Context(), withoutBase); err == nil {
		t.Fatal("an eval job without a base commit was created")
	}
	baseNotEval := request("api:base")
	baseNotEval.BaseSHA = evalBase
	if _, _, err := store.CreateJob(t.Context(), baseNotEval); err == nil {
		t.Fatal("a job that is not an eval job kept a base commit")
	}
	withIssue := evalRequest("eval:issue", "j_replayed", saved.ForRun("hash-4", []byte("x")))
	withIssue.IssueNumber = 7
	if _, _, err := store.CreateJob(t.Context(), withIssue); err == nil {
		t.Fatal("an eval job with an issue was created")
	}
	badBase := evalRequest("eval:bad-base", "j_replayed", saved.ForRun("hash-3", []byte("x")))
	badBase.BaseSHA = "main"
	if _, _, err := store.CreateJob(t.Context(), badBase); err == nil {
		t.Fatal("an eval job with a base commit that is not a SHA was created")
	}
}

func forkRequest(key string) record.NewJob {
	fork := request(key)
	fork.ForkOf, fork.BaseSHA = "j_first", evalBase
	return fork
}

func TestAForkedJobKeepsTheJobItWasForkedFrom(t *testing.T) {
	store := openStore(t)
	fork, _, err := store.CreateJob(t.Context(), forkRequest("fork:first"))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := store.CreateJob(t.Context(), forkRequest("fork:second"))
	if err != nil {
		t.Fatal(err)
	}
	createJob(t, store, "api:other")
	if fork.ForkOf != "j_first" || fork.BaseSHA != evalBase {
		t.Fatalf("fork = %+v", fork)
	}
	if forks, err := store.Forks(t.Context(), "j_first"); err != nil || len(forks) != 2 || forks[0].ID != fork.ID || forks[1].ID != second.ID {
		t.Fatalf("forks = %+v, err = %v, want both, oldest first", forks, err)
	}
	if none, err := store.Forks(t.Context(), ""); err != nil || len(none) != 0 {
		t.Fatalf("forks of no job = %+v, err = %v", none, err)
	}
}

func TestAForkedJobTakesNothingThatBelongsToTheFirst(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	for name, change := range map[string]func(*record.NewJob){
		"without a base commit": func(job *record.NewJob) { job.BaseSHA = "" },
		"with an issue":         func(job *record.NewJob) { job.IssueNumber = 7 },
		"with a parent":         func(job *record.NewJob) { job.ParentJobID = "j_parent" },
		"that is also an eval job": func(job *record.NewJob) {
			*job = evalRequest("eval:fork", "j_first", saved.ForRun("hash-8", []byte("x")))
			job.ForkOf = "j_first"
		},
	} {
		fork := forkRequest("fork:" + name)
		change(&fork)
		if _, _, err := store.CreateJob(t.Context(), fork); err == nil {
			t.Errorf("a forked job %s was created", name)
		}
	}
}
