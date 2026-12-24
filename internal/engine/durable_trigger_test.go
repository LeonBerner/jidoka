package engine_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/sources"
)

func (d durableDatabase) linkingEngine(t *testing.T) *engine.Engine {
	t.Helper()
	e := d.engine(t)
	setFactory(e, &factory.Factory{Pipelines: map[string]factory.Pipeline{
		"triggering": {Name: "triggering", Steps: []runnerv1.Step{
			{Name: "work", Run: "claude -p"},
			{Name: "start-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy"}},
		}},
		"merging": {Name: "merging", OnMerge: []factory.TriggerSpec{{Pipeline: "deploy"}}, MergeGateRun: mergingPipeline().MergeGateRun, Steps: mergingPipeline().Steps},
		"deploy":  {Name: "deploy", Steps: []runnerv1.Step{{Name: "deploy", Run: "make deploy"}}},
	}})
	e.PRInterval = time.Hour
	return e
}

func startLinkedJobs(t *testing.T, e *engine.Engine, d *engine.Durable) {
	t.Helper()
	intake := func(starts orchestrator.Orchestrator) *sources.Intake {
		return &sources.Intake{Orchestrator: starts, Store: e.Store, FactoryStore: e.Snapshots, Live: &live.Settings{Factory: factoryOf(e), Projects: factory.ListedProjects([]string{"owner/repo"}, nil)}}
	}
	durable, unwoken := intake(d), intake(e)
	var failed atomic.Bool
	e.Trigger = func(ctx context.Context, request engine.TriggerRequest) (jobstore.Job, bool, error) {
		first := failed.CompareAndSwap(false, true)
		start := durable
		if first {
			start = unwoken
		}
		job, created, err := start.Trigger(ctx, sources.TriggerRequest{
			Key:         request.Key,
			Pipeline:    request.Pipeline,
			Repo:        request.Repo,
			Prompt:      request.Prompt,
			Vars:        request.Vars,
			ParentJobID: request.ParentJobID,
			MergeSHA:    request.MergeSHA,
			SourceURL:   request.SourceURL,
			By:          request.By,
		})
		if !first {
			return job, created, err
		}
		if err != nil || !created {
			t.Errorf("the first delivery made no linked job: created = %v, err = %v", created, err)
		}
		return job, created, errors.New("the process stopped before the linked job's workflow started")
	}
}

func runsTheLinkedJob(t *testing.T, e *engine.Engine, d *engine.Durable, parentID string) {
	t.Helper()
	run := claim(t, e)
	linked, err := e.Store.ChildJobs(t.Context(), parentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(linked) != 1 || linked[0].ParentJobID != parentID || run.JobID != linked[0].ID {
		t.Fatalf("linked jobs = %+v, queued run of job %s; want one, with that run", linked, run.JobID)
	}
	hadOneWorkflow(t, d, linked[0].ID)
}

func TestALinkedJobStartsWhenItsTriggerIsSentAgain(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.linkingEngine(t)
	d := db.durable(t, e)
	startLinkedJobs(t, e, d)
	lead(t, d)
	parent := startDurableJob(t, d, "triggering")
	completion := succeed(runnerv1.OutcomeNoChange, "Started the deploy.")
	completion.Triggers = []runnerv1.TriggerRequest{{Step: "start-deploy", Pipeline: "deploy"}}
	complete(t, e, claim(t, e).RunID, completion)
	runsTheLinkedJob(t, e, d, parent.ID)
}

func TestAMergeStartsOneLinkedJobUnderTheNextLeader(t *testing.T) {
	db := newDurableDatabase(t)
	first := db.linkingEngine(t)
	setAutoMerge(first, "owner/repo", true)
	withPR(first)
	open := forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}
	fakeForge(first).SetPull("owner/repo", &forgetest.Pull{PR: open, Checks: []forge.Check{{Name: "test", State: forge.CheckPass}}})
	firstLeader := db.durable(t, first)
	stop := lead(t, firstLeader)
	parent := startDurableJob(t, firstLeader, "merging")
	completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass.")
	completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
	handsOver(t, first, completion)
	reaches(t, first, parent.ID, jobs.Done)
	stop()

	second := db.linkingEngine(t)
	secondLeader := db.durable(t, second)
	startLinkedJobs(t, second, secondLeader)
	lead(t, secondLeader)
	runsTheLinkedJob(t, second, secondLeader, parent.ID)
}
