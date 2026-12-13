package sources

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

var (
	evalBase = strings.Repeat("d", 40)
	// mergeSHA is the merge commit a replayed on_merge job was started for.
	mergeSHA = strings.Repeat("9", 40)
)

// evalCandidate stands in for a candidate factory's stored snapshot.
type evalCandidate string

func (c evalCandidate) Hash() string                      { return string(c) }
func (evalCandidate) Keep(context.Context, *sql.Tx) error { return nil }

func newEvalIntake(t *testing.T) *Intake {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	runs := runstore.New(db)
	store := jobstore.New(db, runs)
	return &Intake{Orchestrator: engine.New(engine.Options{Store: store}), Store: store, Runs: runs, Pipelines: candidateFactory("default").Pipeline}
}

// finishedJob runs a job of the default pipeline once, to the end, with a run that measured its change from base.
func finishedJob(t *testing.T, intake *Intake, key, base string) jobstore.Job {
	t.Helper()
	return finishedJobOf(t, intake, key, "default", base)
}

// finishedJobOf is finishedJob for a job of pipeline. A run with no base measured no change.
func finishedJobOf(t *testing.T, intake *Intake, key, pipeline, base string) jobstore.Job {
	t.Helper()
	job, _, err := intake.Store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "api", Repo: "owner/repo", BaseBranch: "develop", Title: "Fix it", Body: "Fix the bug in parse.go", Agent: pipeline,
		Harness: "codex", Model: "gpt-5", Vars: map[string]string{"area": "parser"}, MergeSHA: mergeSHA, CreatedBy: "alice", SourceKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := intake.Store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	claim, err := intake.Store.ClaimRun(t.Context(), "runner", []string{runnerv1.StepsHarness}, time.Now().Add(time.Hour), nil, nil)
	if err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	completion := runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded}
	if base != "" {
		completion.Change = &runnerv1.Change{BaseSHA: base, Files: 2, Additions: 9, Deletions: 1}
	}
	ended := jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."}}
	if _, _, err := intake.Store.CompleteRun(t.Context(), completion, ended, nil, nil); err != nil {
		t.Fatal(err)
	}
	return job
}

func candidateFactory(pipelines ...string) *factory.Factory {
	loaded := &factory.Factory{Pipelines: map[string]factory.Pipeline{}}
	for _, name := range pipelines {
		loaded.Pipelines[name] = factory.Pipeline{Name: name}
	}
	return loaded
}

func TestStartEvalReplaysEachJobFromWhereItStarted(t *testing.T) {
	intake := newEvalIntake(t)
	original := finishedJob(t, intake, "api:original", evalBase)
	request := EvalRequest{Hash: "hash-1", Snapshot: evalCandidate("hash-1"), Factory: candidateFactory("default"), JobIDs: []string{original.ID}, By: "bob"}

	pairs, err := intake.StartEval(t.Context(), request)
	if err != nil || len(pairs) != 1 || pairs[0].Original != original.ID || pairs[0].Trial != 1 {
		t.Fatalf("pairs = %+v, err = %v, want one trial", pairs, err)
	}
	replay, err := intake.Store.Job(t.Context(), pairs[0].Eval)
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Eval || replay.FactorySnapshot != "hash-1" || replay.BaseSHA != evalBase || replay.ReplayOf != original.ID || replay.ParentJobID != "" ||
		replay.Repo != original.Repo || replay.BaseBranch != "develop" || replay.Agent != original.Agent || replay.Harness != "codex" ||
		replay.Model != "gpt-5" || replay.Vars["area"] != "parser" || replay.MergeSHA != mergeSHA || replay.CreatedBy != "bob" {
		t.Fatalf("eval job = %+v", replay)
	}
	if got := intake.Store.Request(t.Context(), replay); got != "Fix the bug in parse.go" {
		t.Fatalf("eval job's request = %q", got)
	}

	again, err := intake.StartEval(t.Context(), request)
	if err != nil || len(again) != 1 || again[0].Eval != replay.ID {
		t.Fatalf("starting the same eval again = %+v, %v, want the same job", again, err)
	}
}

// Each trial of a job is an eval job of its own, and starting the eval again,
// with as many trials or more, starts only the trials it lacks.
func TestStartEvalReplaysEachJobOncePerTrial(t *testing.T) {
	intake := newEvalIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	second := finishedJob(t, intake, "api:second", evalBase)
	start := func(trials int) ([]EvalPair, error) {
		return intake.StartEval(t.Context(), EvalRequest{
			Hash: "hash-1", Snapshot: evalCandidate("hash-1"), Factory: candidateFactory("default"), JobIDs: []string{first.ID, second.ID}, Trials: trials,
		})
	}
	three, err := start(3)
	if err != nil || len(three) != 6 {
		t.Fatalf("pairs = %+v, err = %v, want 3 trials of 2 jobs", three, err)
	}
	for i, pair := range three {
		want := EvalPair{Original: []string{first.ID, second.ID}[i/3], Eval: pair.Eval, Trial: i%3 + 1}
		replay, err := intake.Store.Job(t.Context(), pair.Eval)
		if err != nil || pair != want || replay.Trial != want.Trial || replay.ReplayOf != want.Original {
			t.Fatalf("pair %d = %+v, eval job = %+v, %v, want %+v", i, pair, replay, err, want)
		}
	}
	again, err := start(4)
	if err != nil || len(again) != 8 {
		t.Fatalf("pairs = %+v, err = %v, want 4 trials of 2 jobs", again, err)
	}
	for i, pair := range again {
		if pair.Trial < 4 && pair.Eval != three[i/4*3+pair.Trial-1].Eval {
			t.Errorf("trial %d of %s started again as %s", pair.Trial, pair.Original, pair.Eval)
		}
	}
	if started, err := intake.Store.EvalJobs(t.Context(), "hash-1"); err != nil || len(started) != 8 {
		t.Fatalf("eval jobs = %d, %v, want 8", len(started), err)
	}

	for _, trials := range []int{-1, 6} {
		if _, err := start(trials); !errors.Is(err, ErrInvalidEval) {
			t.Errorf("%d trials: err = %v, want ErrInvalidEval", trials, err)
		}
	}
	many := EvalRequest{Hash: "hash-2", Snapshot: evalCandidate("hash-2"), Factory: candidateFactory("default"), Touched: []string{"default"}, Count: 21, Trials: 5}
	if _, err := intake.StartEval(t.Context(), many); !errors.Is(err, ErrInvalidEval) {
		t.Errorf("21 jobs of 5 trials: err = %v, want ErrInvalidEval", err)
	}
}

func TestStartEvalRefusesWhatItCannotReplayAndStartsNothing(t *testing.T) {
	intake := newEvalIntake(t)
	measured := finishedJob(t, intake, "api:measured", evalBase)
	unmeasured, _, err := intake.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "T", Body: "B", Agent: "default", CreatedBy: "alice", SourceKey: "api:unmeasured"})
	if err != nil {
		t.Fatal(err)
	}
	evalJob, _, err := intake.Store.CreateJob(t.Context(), jobstore.NewJob{
		Source: jobstore.OriginEval, Repo: "owner/repo", Title: "T", Body: "B", Agent: "default", CreatedBy: "alice",
		SourceKey: "eval:hash-1:" + measured.ID + ":1", Snapshot: evalCandidate("hash-1"), BaseSHA: evalBase, ReplayOf: measured.ID, Trial: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	valid := candidateFactory("default")
	for name, ids := range map[string][]string{
		"an unknown job":    {measured.ID, "j_missing"},
		"a job named twice": {measured.ID, measured.ID},
		"no base commit":    {measured.ID, unmeasured.ID},
		"an eval job":       {evalJob.ID},
	} {
		_, err := intake.StartEval(t.Context(), EvalRequest{Hash: "hash-2", Snapshot: evalCandidate("hash-2"), Factory: valid, JobIDs: ids})
		if !errors.Is(err, ErrInvalidEval) {
			t.Errorf("%s: err = %v, want ErrInvalidEval", name, err)
		}
	}
	missingPipeline := EvalRequest{Hash: "hash-2", Snapshot: evalCandidate("hash-2"), Factory: candidateFactory("other"), JobIDs: []string{measured.ID}}
	if _, err := intake.StartEval(t.Context(), missingPipeline); !errors.Is(err, ErrInvalidEval) {
		t.Errorf("a missing pipeline: err = %v, want ErrInvalidEval", err)
	}
	if started, err := intake.Store.EvalJobs(t.Context(), "hash-2"); err != nil || len(started) != 0 {
		t.Fatalf("eval jobs = %d, %v, want none started", len(started), err)
	}
}

// A candidate tries other steps and prompts, never other runners: its pipeline
// asks for at least the isolation and every runs_on label of the current
// factory's pipeline of that name.
func TestStartEvalRefusesACandidateThatWouldRunWhereThePipelineMayNot(t *testing.T) {
	intake := newEvalIntake(t)
	original := finishedJob(t, intake, "api:original", evalBase)
	current := factory.Pipeline{Name: "default", Isolation: runnerv1.IsolationContainer, RunsOn: []string{"trusted"}}
	intake.Pipelines = (&factory.Factory{Pipelines: map[string]factory.Pipeline{"default": current}}).Pipeline
	start := func(hash string, tried factory.Pipeline) error {
		candidate := &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": tried}}
		_, err := intake.StartEval(t.Context(), EvalRequest{Hash: hash, Snapshot: evalCandidate(hash), Factory: candidate, JobIDs: []string{original.ID}})
		return err
	}
	for name, tried := range map[string]factory.Pipeline{
		"less isolation":   {Name: "default", Isolation: runnerv1.IsolationNone, RunsOn: []string{"trusted"}},
		"a label left out": {Name: "default", Isolation: runnerv1.IsolationContainer},
		"another label":    {Name: "default", Isolation: runnerv1.IsolationContainer, RunsOn: []string{"gpu"}},
		"no placement":     {Name: "default"},
	} {
		if err := start(name, tried); !errors.Is(err, ErrInvalidEval) {
			t.Errorf("%s: err = %v, want ErrInvalidEval", name, err)
		}
	}
	if err := start("stricter", factory.Pipeline{Name: "default", Isolation: runnerv1.IsolationGVisor, RunsOn: []string{"gpu", "trusted"}}); err != nil {
		t.Fatalf("a candidate that asks for more isolation and labels: %v", err)
	}
	intake.Pipelines = candidateFactory("other").Pipeline
	if err := start("gone", current); !errors.Is(err, ErrInvalidEval) {
		t.Errorf("a pipeline the current factory does not have: err = %v, want ErrInvalidEval", err)
	}
}

// An eval that names no job replays the newest jobs of the pipelines the
// candidate changes that it can replay: finished, and with a commit to start
// from.
func TestStartEvalPicksTheNewestFinishedJobsOfThePipelinesTheCandidateChanges(t *testing.T) {
	intake := newEvalIntake(t)
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	intake.Store.SetClock(func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	})
	oldest := finishedJob(t, intake, "api:oldest", evalBase)
	finishedJobOf(t, intake, "api:other", "other", evalBase)
	newer := finishedJob(t, intake, "api:newer", evalBase)
	finishedJob(t, intake, "api:unmeasured", "")
	newest := finishedJob(t, intake, "api:newest", evalBase)
	pick := func(hash string, touched []string, count int) ([]string, error) {
		pairs, err := intake.StartEval(t.Context(), EvalRequest{Hash: hash, Snapshot: evalCandidate(hash), Factory: candidateFactory("default", "other"), Touched: touched, Count: count})
		originals := make([]string, 0, len(pairs))
		for _, pair := range pairs {
			originals = append(originals, pair.Original)
		}
		return originals, err
	}

	if got, err := pick("hash-two", []string{"default"}, 2); err != nil || !slices.Equal(got, []string{newest.ID, newer.ID}) {
		t.Fatalf("two picked = %v, %v, want the newest two of default that started from a commit", got, err)
	}
	if got, err := pick("hash-all", []string{"default"}, 0); err != nil || !slices.Equal(got, []string{newest.ID, newer.ID, oldest.ID}) {
		t.Fatalf("picked with no count = %v, %v, want up to 20", got, err)
	}
	for name, touched := range map[string][]string{"no pipeline changed": nil, "no job to replay": {"review"}} {
		if _, err := pick("hash-none", touched, 0); !errors.Is(err, ErrNothingToReplay) {
			t.Errorf("%s: err = %v, want ErrNothingToReplay", name, err)
		}
	}
	for _, count := range []int{-1, 101} {
		if _, err := pick("hash-bad", []string{"default"}, count); !errors.Is(err, ErrInvalidEval) {
			t.Errorf("count %d: err = %v, want ErrInvalidEval", count, err)
		}
	}
}
