package engine

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/sources"
)

// linkingEngine opens an engine whose pipelines start a deploy from a
// trigger: step and from an on_merge: rule. It looks at pull requests once an
// hour, so after a leader's launch the supervisor gives no job a workflow
// while a test runs.
func (d durableDatabase) linkingEngine(t *testing.T) *Engine {
	t.Helper()
	e := d.engine(t)
	e.Factory = &factory.Factory{Pipelines: map[string]factory.Pipeline{
		"triggering": {Name: "triggering", Steps: []runnerv1.Step{
			{Name: "work", Run: "claude -p"},
			{Name: "start-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy"}},
		}},
		"merging": {Name: "merging", OnMerge: []factory.TriggerSpec{{Pipeline: "deploy"}}, Steps: testPipeline().Steps},
		"deploy":  {Name: "deploy", Steps: []runnerv1.Step{{Name: "deploy", Run: "make deploy"}}},
	}}
	e.PRInterval = time.Hour
	return e
}

// startLinkedJobs has e start linked jobs through an intake whose orchestrator
// is d, as the control plane does. The first trigger it is sent makes the
// linked job but fails before it starts the job's workflow, so the outbox sends
// the row again.
func startLinkedJobs(t *testing.T, e *Engine, d *Durable) {
	t.Helper()
	intake := func(starts orchestrator.Orchestrator) *sources.Intake {
		return &sources.Intake{Orchestrator: starts, Store: e.Store, FactoryStore: e.Snapshots, Repositories: []string{"owner/repo"}, Pipelines: e.Factory.Pipeline}
	}
	durable, unwoken := intake(d), intake(e)
	var failed atomic.Bool
	e.Trigger = func(ctx context.Context, request TriggerRequest) (jobstore.Job, bool, error) {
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

// runsTheLinkedJob waits for the run of the parent's one linked job, which only
// the linked job's workflow queues.
func runsTheLinkedJob(t *testing.T, e *Engine, d *Durable, parentID string) {
	t.Helper()
	run := claim(t, e)
	linked, err := e.Store.ChildJobs(t.Context(), parentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(linked) != 1 || linked[0].ParentJobID != parentID || run.JobID != linked[0].ID {
		t.Fatalf("linked jobs = %+v, queued run of job %s; want one, with that run", linked, run.JobID)
	}
	if workflows := workflowsOf(t, d, linked[0].ID); len(workflows) != 1 {
		t.Fatalf("the linked job had %d workflows, want 1", len(workflows))
	}
}

// A trigger: step whose first delivery made the linked job but did not start
// its workflow starts it when the row is sent again, long before the
// supervisor would look.
func TestALinkedJobStartsWhenItsTriggerIsSentAgain(t *testing.T) {
	db := newDurableDatabase(t)
	e := db.linkingEngine(t)
	d := db.durable(t, e)
	startLinkedJobs(t, e, d)
	lead(t, d)
	parent := startDurableJob(t, d, "triggering")
	completion := succeed(runnerv1.OutcomeNoChange, "Started the deploy.")
	completion.Triggers = []runnerv1.TriggerRequest{{Step: "start-deploy", Pipeline: "deploy"}}
	if err := e.Complete(t.Context(), claim(t, e).RunID, completion); err != nil {
		t.Fatal(err)
	}
	runsTheLinkedJob(t, e, d, parent.ID)
}

// An on_merge: rule's row, written when one leader merged the parent's pull
// request, is sent by the next leader, which makes the linked job once and
// starts it, though its first delivery failed before the job's workflow
// started.
func TestAMergeStartsOneLinkedJobUnderTheNextLeader(t *testing.T) {
	db := newDurableDatabase(t)
	first := db.linkingEngine(t)
	first.AutoMerge = true
	withPR(first)
	open := forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}
	fakeForge(first).SetPull("owner/repo", &forgetest.Pull{PR: open, Checks: []forge.Check{{Name: "test", State: forge.CheckPass}}})
	firstLeader := db.durable(t, first)
	stop := lead(t, firstLeader)
	parent := startDurableJob(t, firstLeader, "merging")
	completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass.")
	completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
	if err := first.Complete(t.Context(), claim(t, first).RunID, completion); err != nil {
		t.Fatal(err)
	}
	// The first leader starts no linked jobs, so it stops with the row unsent.
	reaches(t, first, parent.ID, jobs.Done)
	stop()

	second := db.linkingEngine(t)
	secondLeader := db.durable(t, second)
	startLinkedJobs(t, second, secondLeader)
	lead(t, secondLeader)
	runsTheLinkedJob(t, second, secondLeader, parent.ID)
}
