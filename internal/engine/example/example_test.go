// Package example is a second program on the core. It runs jobs with no control plane.
package example

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

const ana jobs.ActsFor = "user:ana"

type onlyAna struct{}

func (onlyAna) Check(_ context.Context, request access.Request) error {
	if request.ActsFor != ana {
		return &access.Refusal{Request: request, Reason: "only Ana uses this program"}
	}
	return nil
}

func (onlyAna) ReadFor(_ context.Context, _ jobs.ActsFor, repos []string) ([]string, error) {
	return repos, nil
}

func (onlyAna) Credit(context.Context, jobs.ActsFor, string) (forge.Identity, error) {
	return forge.Identity{Name: "ana"}, nil
}

type program struct {
	*testing.T
	core *engine.Engine
}

func TestAProgramRunsAJobPastALostRunnerAndAGate(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	store := jobstore.New(db)
	store.SetClock(func() time.Time { return now })
	pipeline := factory.Pipeline{Name: "default", Steps: []runnerv1.Step{
		{Name: "write", Run: "./write.sh"},
		{Name: "approve", Gate: &runnerv1.Gate{Message: "Publish it?"}},
		{Name: "publish", Run: "./publish.sh"},
	}}
	core, err := engine.New(engine.Options{
		Store:  store,
		Access: onlyAna{},
		Live:   &live.Settings{Factory: &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": pipeline}}, RunTimeout: time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := program{T: t, core: core}

	job, _, err := core.Start(t.Context(), record.NewJob{Source: "cli", SourceKey: "1", Repo: "ana/notes", Title: "Write a note", Body: "Write a note about today.", Agent: "default", CreatedBy: "ana", ActsFor: ana})
	if err != nil {
		t.Fatal(err)
	}

	lost := p.nextRun(job.ID, "laptop")
	now = now.Add(engine.LeaseDuration + time.Second)
	if err := core.ExpireLeases(t.Context()); err != nil {
		t.Fatal(err)
	}

	const pastTheBackoff = time.Minute
	now = now.Add(pastTheBackoff)
	written := p.nextRun(job.ID, "desktop")
	if written.RunID == lost.RunID || written.ResumeFromStep != "" {
		t.Fatalf("the run after the lost runner = %+v, want a new run from the first step", written)
	}
	p.complete(written, runnerv1.Completion{State: "waiting", GateStep: "approve", Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "abc123"}})
	p.want(job.ID, jobs.Waiting)

	if _, err := core.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "ben", ActsFor: "user:ben"}); access.Refused(err) == nil {
		t.Fatalf("Ben approves a gate of Ana's program: %v, want a refusal", err)
	}
	if _, err := core.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "ana", ActsFor: ana}); err != nil {
		t.Fatal(err)
	}

	published := p.nextRun(job.ID, "desktop")
	if published.ResumeFromStep != "publish" {
		t.Fatalf("the run after the gate starts at %q, want publish", published.ResumeFromStep)
	}
	p.complete(published, runnerv1.Completion{State: "succeeded", Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Published the note."}})
	p.want(job.ID, jobs.Done)
}

func (p program) nextRun(jobID, runner string) *runnerv1.RunRequest {
	p.Helper()
	// A program that stays up calls Start, Signal and Cancel on an engine.Durable,
	// because only those wake the job so that it advances.
	if _, err := p.core.Advance(p.Context(), jobID); err != nil {
		p.Fatal(err)
	}
	run, err := p.core.Assign(p.Context(), runner, runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || run == nil {
		p.Fatalf("%s got run %v, %v", runner, run, err)
	}
	return run
}

func (p program) complete(run *runnerv1.RunRequest, completion runnerv1.Completion) {
	p.Helper()
	if err := p.core.Complete(p.Context(), run.RunID, completion); err != nil {
		p.Fatal(err)
	}
}

func (p program) want(jobID string, state jobs.State) {
	p.Helper()
	job, err := p.core.Store.Job(p.Context(), jobID)
	if err != nil || job.State != state {
		p.Fatalf("the job is %s, %v, want %s", job.State, err, state)
	}
}
