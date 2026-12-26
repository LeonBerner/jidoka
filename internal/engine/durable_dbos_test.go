package engine_test

import (
	"context"
	"crypto/rand"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/engine/enginetest"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/orchestrator"
	"github.com/LeonBerner/tsune/internal/runs"
)

type durableDatabase struct {
	path, schema string
}

func newDurableDatabase(t *testing.T) durableDatabase {
	t.Helper()
	pgURL := os.Getenv(databasetest.Env)
	if pgURL == "" {
		path := databasetest.SQLitePath(t)
		durableTemplate.Copy(t, path)
		return durableDatabase{path: path}
	}
	found := durableDatabase{path: databasetest.PostgresSchema(t, pgURL), schema: "dbos_" + strings.ToLower(rand.Text()[:12])}
	db, err := database.Open(found.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = db.Pool().ExecContext(ctx, "DROP SCHEMA IF EXISTS "+found.schema+" CASCADE")
		_ = db.Close()
	})
	return found
}

var durableTemplate = databasetest.NewTemplate(func(path string) error {
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	jobEngine, err := engine.New(engine.Options{Store: jobstore.New(db), Access: enginetest.Anyone{}})
	if err != nil {
		return err
	}
	durable, err := engine.NewDurable(jobEngine, path)
	if err != nil {
		return err
	}
	return durable.Close()
})

func (d durableDatabase) durable(t *testing.T, e *engine.Engine) *engine.Durable {
	t.Helper()
	address := d.path
	if d.schema != "" {
		// An engine that leads keeps two of these connections, so a pool of 2 hangs.
		address += "&pool_max_conns=4"
	}
	durable, err := engine.NewDurableIn(e, address, d.schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = durable.Close() })
	return durable
}

func waitsAtTheGate(t *testing.T, d *engine.Durable, jobID string) {
	t.Helper()
	within(t, "the job's workflow to wait at the gate", func() bool {
		workflows := workflowsOf(t, d, jobID)
		if len(workflows) != 1 {
			return false
		}
		recorded, err := dbos.GetWorkflowSteps(d.Client(), workflows[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		advanced := 0
		for _, step := range recorded {
			if step.StepName == "advance" {
				advanced++
			}
		}
		return advanced >= 2 && recorded[len(recorded)-1].StepName == "DBOS.sleep"
	})
}

func workflowsOf(t *testing.T, d *engine.Durable, jobID string) []dbos.WorkflowStatus {
	t.Helper()
	listed, err := dbos.ListWorkflows(d.Client(), dbos.WithFilterWorkflowIDPrefix(jobID+"-"))
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

func hadOneWorkflow(t *testing.T, d *engine.Durable, jobID string) {
	t.Helper()
	if workflows := workflowsOf(t, d, jobID); len(workflows) != 1 {
		t.Fatalf("job %s had %d workflows, want 1", jobID, len(workflows))
	}
}

func oneWorkflowDidTheWork(t *testing.T, d *engine.Durable, jobID string) {
	t.Helper()
	workflows := workflowsOf(t, d, jobID)
	if len(workflows) == 0 {
		t.Fatal("the job had no workflow")
	}
	for i, late := range workflows[1:] {
		steps, err := dbos.GetWorkflowSteps(d.Client(), late.ID)
		if err != nil {
			t.Fatal(err)
		}
		before := workflows[i]
		overlaps := !late.StartedAt.IsZero() && (before.CompletedAt.IsZero() || late.StartedAt.Before(before.CompletedAt))
		if overlaps || len(steps) > 1 {
			t.Fatalf("workflow %s took %d steps from %s, and the one before it ended at %s; want one workflow at a time, and only a look at the ended job", late.ID, len(steps), late.StartedAt, before.CompletedAt)
		}
	}
}

func ends(t *testing.T, d *engine.Durable, jobID string) {
	t.Helper()
	within(t, "the job's workflow to end", func() bool {
		for _, workflow := range workflowsOf(t, d, jobID) {
			if workflow.Status != dbos.WorkflowStatusSuccess {
				return false
			}
		}
		return true
	})
}

func waitsForARunner(t *testing.T, d *engine.Durable, jobID string) {
	t.Helper()
	within(t, "the job's workflow to wait for a runner", func() bool {
		workflows := workflowsOf(t, d, jobID)
		if len(workflows) != 1 {
			return false
		}
		recorded, err := dbos.GetWorkflowSteps(d.Client(), workflows[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(recorded) > 0 && recorded[len(recorded)-1].StepName == "DBOS.sleep"
	})
}

func TestANewLeaderRecoversTheWorkflowsOfTheLast(t *testing.T) {
	db := newDurableDatabase(t)
	first := db.engine(t)
	firstLeader := db.durable(t, first)
	stop := lead(t, firstLeader)
	job := startDurableJob(t, firstLeader, "gated")
	pauseAtTheGate(t, first, claim(t, first))
	waitsAtTheGate(t, firstLeader, job.ID)
	before := workflowsOf(t, firstLeader, job.ID)[0].ID
	stop()

	second := db.engine(t)
	secondLeader := db.durable(t, second)
	lead(t, secondLeader)
	if _, err := secondLeader.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice"}); err != nil {
		t.Fatal(err)
	}
	if resumed := claim(t, second); resumed.JobID != job.ID || resumed.ResumeFromStep != "work" {
		t.Fatalf("resumed run = %+v", resumed)
	}
	if after := workflowsOf(t, secondLeader, job.ID); len(after) != 1 || after[0].ID != before || after[0].ExecutorID != "leader" {
		t.Fatalf("workflow before = %s, after = %+v; want the same one", before, after)
	}
}

func TestAWakeAfterADurableJobEndedChangesNothing(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "default")
	claim(t, e)
	if _, err := d.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	ends(t, d, job.ID)
	before := eventsOf(t, e, job.ID)

	d.WakeJob(job.ID)
	ends(t, d, job.ID)
	if workflows := workflowsOf(t, d, job.ID); len(workflows) < 2 {
		t.Fatalf("the late wake started no workflow: %+v", workflows)
	}
	oneWorkflowDidTheWork(t, d, job.ID)
	if after := eventsOf(t, e, job.ID); !maps.Equal(before, after) {
		t.Fatalf("events before the wake = %v, after = %v", before, after)
	}
}

func TestADurableJobMovesWhenItsWakeCameAsItsWorkflowEnded(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	e.PRInterval = time.Hour
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "default")
	complete(t, e, claim(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
	ends(t, d, job.ID)

	if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice"}); err != nil {
		t.Fatal(err)
	}
	d.WorkflowEnded(job.ID, workflowsOf(t, d, job.ID)[0].ID)
	if again := claim(t, e); again.JobID != job.ID {
		t.Fatalf("run = %+v, want the rerun of %s", again, job.ID)
	}
}

func TestAnEndedWorkflowThatStaysPendingDoesNotHoldTheOtherJobs(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.engine(t)
	e.PRInterval = time.Hour
	d := db.durable(t, e)
	lead(t, d)
	job := startDurableJob(t, d, "default")
	complete(t, e, claim(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})
	ends(t, d, job.ID)
	stuck := startDurableJob(t, d, "default")
	claim(t, e)
	within(t, "the workflow of the second job to be pending", func() bool {
		return workflowsOf(t, d, stuck.ID)[0].Status == dbos.WorkflowStatusPending
	})

	if _, err := e.Signal(t.Context(), job.ID, orchestrator.Rerun{By: "alice"}); err != nil {
		t.Fatal(err)
	}
	d.WorkflowEnded(stuck.ID, workflowsOf(t, d, stuck.ID)[0].ID)
	d.WorkflowEnded(job.ID, workflowsOf(t, d, job.ID)[0].ID)
	if again := claim(t, e); again.JobID != job.ID {
		t.Fatalf("run = %+v, want the rerun of %s", again, job.ID)
	}
}
