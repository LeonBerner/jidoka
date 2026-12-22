package engine_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	scorestore "github.com/LeonBerner/jidoka/internal/scores/store"
)

func (e *onMergeTestEnv) kept(t *testing.T) []scorestore.Score {
	t.Helper()
	found, err := e.scores.List(t.Context(), scorestore.Filter{EveryRepo: true, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func (e *onMergeTestEnv) assignScorer(t *testing.T, pipeline string) (scored, scorer jobstore.Job, request *runnerv1.RunRequest) {
	t.Helper()
	ctx := t.Context()
	scored, req := e.startParent(t, "scored", pipeline, nil, "Add a retry")
	e.judge(t, req, nil)
	e.pr = &forge.PR{Number: 42, Merged: true, MergeSHA: strings.Repeat("a", 40), ChangedAt: time.Now().UTC()}
	engine.AdvanceJobs(t, e.eng, scored.ID)
	deliverOutbox(t, e.eng)
	children, err := e.store.ChildJobs(ctx, scored.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children = %+v (err=%v), want 1", children, err)
	}
	e.pr = nil
	engine.AdvanceJobs(t, e.eng, children[0].ID)
	request, err = e.eng.Assign(ctx, "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || request == nil || request.JobID != children[0].ID {
		t.Fatalf("Assign = %+v, err = %v", request, err)
	}
	return scored, children[0], request
}

func scoredRun(state runs.State, score *runnerv1.Score) runnerv1.Completion {
	completion := runnerv1.Completion{State: string(state), Score: score, Stages: []runnerv1.StageResult{
		{Name: "check-env", State: string(state), Agents: []runnerv1.Agent{{Name: "score", Harness: "claude", Model: "opus"}}},
	}}
	if state == runs.Succeeded {
		completion.Report = &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Scored."}
	} else {
		completion.FailedStep, completion.Error = "check-env", "it broke"
	}
	return completion
}

func TestAScoreIsKeptAndLeavesTheScoredJobAsItWas(t *testing.T) {
	env := newOnMergeTestEnv(t)
	ctx := t.Context()
	scored, scorer, request := env.assignScorer(t, "feature")
	before, err := env.store.Job(ctx, scored.ID)
	if err != nil {
		t.Fatal(err)
	}
	log, err := env.store.Events(ctx, scored.ID)
	if err != nil {
		t.Fatal(err)
	}

	done := scoredRun(runs.Succeeded, &runnerv1.Score{Step: "check-env", Score: 4, Summary: "Small and tested."})
	if err := env.eng.Complete(ctx, request.RunID, done); err != nil {
		t.Fatal(err)
	}
	late := scoredRun(runs.Succeeded, &runnerv1.Score{Step: "check-env", Score: 1, Summary: "Sent after the run ended."})
	if err := env.eng.Complete(ctx, request.RunID, late); err == nil {
		t.Fatal("a run that ended took a second completion")
	}
	kept := env.kept(t)
	if len(kept) != 1 || kept[0].ScoredAt.IsZero() {
		t.Fatalf("scores = %+v, want one with a time", kept)
	}
	kept[0].ScoredAt = time.Time{}
	want := scorestore.Score{JobID: scored.ID, ScorerJobID: scorer.ID, Repo: "owner/repo", Pipeline: "feature", Model: "opus", Score: 4, Summary: "Small and tested."}
	if kept[0] != want {
		t.Fatalf("score = %+v, want %+v", kept[0], want)
	}

	after, err := env.store.Job(ctx, scored.ID)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("the scored job changed (err=%v):\n%+v\n%+v", err, before, after)
	}
	if now, err := env.store.Events(ctx, scored.ID); err != nil || len(now) != len(log) {
		t.Fatalf("the scored job's log went from %d to %d events (err=%v)", len(log), len(now), err)
	}
}

func TestAScoreWithNoModelAndFromARunThatFailedIsKept(t *testing.T) {
	env := newOnMergeTestEnv(t)
	_, _, request := env.assignScorer(t, "feature")
	failed := scoredRun(runs.Failed, &runnerv1.Score{Step: "check-env", Score: 2, Summary: "Misses a case."})
	failed.Stages[0].Agents[0].Model = ""
	if err := env.eng.Complete(t.Context(), request.RunID, failed); err != nil {
		t.Fatal(err)
	}
	if kept := env.kept(t); len(kept) != 1 || kept[0].Model != "" || kept[0].Score != 2 {
		t.Fatalf("scores = %+v, want one with no model", kept)
	}
}

func TestOnlyAJobThatAMergeStartedKeepsAScore(t *testing.T) {
	env := newOnMergeTestEnv(t)
	_, request := env.startParent(t, "plain", "feature", nil, "Add a retry")
	if err := env.eng.Complete(t.Context(), request.RunID, scoredRun(runs.Succeeded, &runnerv1.Score{Step: "check-env", Score: 5, Summary: "I did well."})); err != nil {
		t.Fatal(err)
	}
	if kept := env.kept(t); len(kept) != 0 {
		t.Fatalf("a job scored its own work: %+v", kept)
	}
}

func TestACompletionWithAScoreNoRunnerCouldSendIsRefused(t *testing.T) {
	env := newOnMergeTestEnv(t)
	_, _, request := env.assignScorer(t, "feature")
	err := env.eng.Complete(t.Context(), request.RunID, scoredRun(runs.Succeeded, &runnerv1.Score{Step: "check-env", Score: 9, Summary: "S"}))
	if !errors.Is(err, engine.ErrInvalidCompletion) {
		t.Fatalf("err = %v, want ErrInvalidCompletion", err)
	}
	if kept := env.kept(t); len(kept) != 0 {
		t.Fatalf("scores = %+v", kept)
	}
}
