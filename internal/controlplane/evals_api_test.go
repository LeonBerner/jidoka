package controlplane

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func (f *fixture) evalClient() jidokav1connect.EvalServiceClient {
	return jidokav1connect.NewEvalServiceClient(f.http.Client(), f.http.URL+"/api")
}

var candidateFiles = map[string]string{"pipelines/default.yaml": "description: The candidate.\nsteps:\n  - name: work\n    run: candidate.sh\n"}

// finishWithChange runs the job to its end, through the runner route, with a run
// that measured its change from base.
func (f *fixture) finishWithChange(t *testing.T, jobID, base string) {
	t.Helper()
	advance(t, f.server.engine, jobID)
	run, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || run == nil {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
	tokens := int64(700)
	completion := runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
		Tokens: &tokens,
		Change: &runnerv1.Change{BaseSHA: base, Files: 2, Additions: 30, Deletions: 5},
	}
	f.mustComplete(t, f.token, run.RunID, completion)
}

func TestAnEvalStartsReplaysAndReportsThem(t *testing.T) {
	f := newFixture(t)
	base := strings.Repeat("f", 40)
	original := f.assign(t, "eval-original")
	f.finishWithChange(t, original.ID, base)

	started, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: candidateFiles, JobIds: []string{original.ID}, Trials: 2}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	if started.Msg.Eval == "" || len(started.Msg.Jobs) != 2 || started.Msg.Jobs[0].OriginalJobId != original.ID || started.Msg.Jobs[0].Trial != 1 || started.Msg.Jobs[1].Trial != 2 {
		t.Fatalf("started = %+v, want 2 trials of the job", started.Msg)
	}
	replay, err := f.store.Job(t.Context(), started.Msg.Jobs[0].EvalJobId)
	if err != nil || !replay.Eval || replay.BaseSHA != base {
		t.Fatalf("eval job = %+v, err = %v", replay, err)
	}

	report, err := f.evalClient().GetEval(t.Context(), withToken(connect.NewRequest(&jidokav1.GetEvalRequest{Eval: started.Msg.Eval}), f.token))
	if err != nil || len(report.Msg.Rows) != 2 || report.Msg.Rows[1].Trial != 2 {
		t.Fatalf("report = %+v, err = %v, want a row for each trial", report, err)
	}
	if got := report.Msg.Eval; got.GetName() != started.Msg.Eval || got.GetJobs() != 2 || got.GetEnded() != 0 || got.GetLive().GetJobs() != 0 || got.GetCandidate().GetJobs() != 0 {
		t.Fatalf("eval = %+v, want two eval jobs, still queued, so no totals yet", got)
	}
	row := report.Msg.Rows[0]
	if row.Trial != 1 {
		t.Fatalf("the first row is trial %d, want 1", row.Trial)
	}
	if got := row.Original; got.JobId != original.ID || got.State != jidokav1.JobState_JOB_STATE_DONE || got.Tokens != 700 || got.RunTime == nil ||
		got.Change.GetBaseSha() != base || got.Change.GetFiles() != 2 || got.Change.GetAdditions() != 30 || got.Change.GetDeletions() != 5 {
		t.Fatalf("original = %+v", got)
	}
	if got := row.Eval; got.JobId != replay.ID || got.State != jidokav1.JobState_JOB_STATE_QUEUED || got.Change != nil || got.Cost != nil || got.RunTime != nil {
		t.Fatalf("eval = %+v", got)
	}
}

// Two evals of the same job compare trial by trial, and a reader may compare
// them. With no eval job ended, neither is better.
func TestEvalsCompareOverTheJobsBothReplayed(t *testing.T) {
	f := newFixture(t)
	original := f.assign(t, "eval-original")
	f.finishWithChange(t, original.ID, strings.Repeat("f", 40))
	start := func(description string) string {
		files := map[string]string{"pipelines/default.yaml": "description: " + description + "\nsteps:\n  - name: work\n    run: candidate.sh\n"}
		started, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: files, JobIds: []string{original.ID}, Trials: 2}), f.token))
		if err != nil {
			t.Fatal(err)
		}
		return started.Msg.Eval
	}
	router, baseline := start("The router."), start("The baseline.")
	reader, err := f.identity.CreateScopedToken(t.Context(), "ci-read", identity.RoleOperator, identity.ScopeRead, identity.Maker{})
	if err != nil {
		t.Fatal(err)
	}
	compare := func(names ...string) (*jidokav1.CompareEvalsResponse, error) {
		response, err := f.evalClient().CompareEvals(t.Context(), withToken(connect.NewRequest(&jidokav1.CompareEvalsRequest{Evals: names}), reader))
		if err != nil {
			return nil, err
		}
		return response.Msg, nil
	}

	compared, err := compare(router, baseline)
	if err != nil || len(compared.JobIds) != 1 || compared.JobIds[0] != original.ID || len(compared.Evals) != 2 || compared.Evals[0].Name != router {
		t.Fatalf("compared = %+v, err = %v", compared, err)
	}
	if trials := compared.Evals[1].Trials; len(trials) != 2 || trials[1].Trial != 2 || trials[1].Jobs != 1 || trials[1].Ended != 0 {
		t.Fatalf("baseline's trials = %+v, want 2 trials of one queued eval job", trials)
	}
	if verdicts := compared.Verdicts; len(verdicts) != 1 || verdicts[0].A != router || verdicts[0].B != baseline || verdicts[0].Better != "" ||
		verdicts[0].JudgedBy != jidokav1.EvalJudgedBy_EVAL_JUDGED_BY_MERGE_GATE {
		t.Fatalf("verdicts = %+v, want a tie by the merge gate, since neither ran held-out tests", verdicts)
	}
	for name, names := range map[string][]string{"one eval": {router}, "an eval named twice": {router, " " + router}} {
		if _, err := compare(names...); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want invalid argument", name, err)
		}
	}
	if _, err := compare(router, "nothing"); codeOf(err) != connect.CodeNotFound {
		t.Errorf("an unknown eval: err = %v, want not found", err)
	}
}

// finishedJob runs a job of pipeline to done through the store, with a run that
// measured its change from base.
func finishedJob(t *testing.T, store *jobstore.Store, key, pipeline, base string) jobstore.Job {
	t.Helper()
	job, _, err := store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/alpha", Title: "T", Body: "Do it", Agent: pipeline, CreatedBy: "alice", SourceKey: key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, time.Now().Add(time.Hour), nil, nil)
	if err != nil || claim == nil {
		t.Fatalf("claim = %+v, err = %v", claim, err)
	}
	completion := runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Change: &runnerv1.Change{BaseSHA: base, Files: 1, Additions: 3}}
	ended := jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."}}
	if _, _, err := store.CompleteRun(t.Context(), completion, ended, nil, nil); err != nil {
		t.Fatal(err)
	}
	return job
}

// With no job named, an eval of the factory directory replays the newest
// finished jobs of the pipelines its changes touch.
func TestAnEvalOfTheFactoryDirectoryReplaysTheJobsOfThePipelinesItChanges(t *testing.T) {
	f := newReloadFixture(t)
	base := strings.Repeat("a", 40)
	touched := finishedJob(t, f.store, "api:default", "default", base)
	finishedJob(t, f.store, "api:legacy", "legacy", base)
	writeFile(t, filepath.Join(f.factoryDir, "pipelines", "default.yaml"), "description: Default v2.\nsteps:\n  - name: work\n    run: echo new-step\n")

	started, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{CandidateOnDisk: true}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	if len(started.Msg.Jobs) != 1 || started.Msg.Jobs[0].OriginalJobId != touched.ID {
		t.Fatalf("started = %+v, want the default pipeline's job alone", started.Msg)
	}
	report, err := f.evalClient().GetEval(t.Context(), withToken(connect.NewRequest(&jidokav1.GetEvalRequest{Eval: started.Msg.Eval}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Msg.Eval; got.GetName() != started.Msg.Eval || got.GetJobs() != 1 || got.GetEnded() != 0 || got.GetStartedBy() != "alice" || got.GetStartedAt() == nil {
		t.Fatalf("eval = %+v", got)
	}
	listed, err := f.evalClient().ListEvals(t.Context(), withToken(connect.NewRequest(&jidokav1.ListEvalsRequest{}), f.token))
	if err != nil || len(listed.Msg.Evals) != 1 || listed.Msg.Evals[0].GetName() != started.Msg.Eval || listed.Msg.Evals[0].GetJobs() != 1 {
		t.Fatalf("evals = %+v, err = %v", listed, err)
	}
}

func TestAnEvalOfTheFactoryDirectoryNeedsAChangeItCanTry(t *testing.T) {
	f := newReloadFixture(t)
	start := func(client jidokav1connect.EvalServiceClient, request *jidokav1.StartEvalRequest) connect.Code {
		t.Helper()
		_, err := client.StartEval(t.Context(), withToken(connect.NewRequest(request), f.token))
		return codeOf(err)
	}
	onDisk := &jidokav1.StartEvalRequest{CandidateOnDisk: true}
	if got := start(f.evalClient(), onDisk); got != connect.CodeFailedPrecondition {
		t.Errorf("an unchanged factory directory = %v, want failed precondition", got)
	}
	if got := start(f.evalClient(), &jidokav1.StartEvalRequest{CandidateOnDisk: true, FactoryFiles: candidateFiles}); got != connect.CodeInvalidArgument {
		t.Errorf("files sent with candidate_on_disk = %v, want invalid argument", got)
	}

	writeFile(t, filepath.Join(f.factoryDir, "pipelines", "legacy.yaml"), "description: Legacy v2.\nsteps:\n  - name: legacy-step\n    run: echo legacy-run-2\n")
	if got := start(f.evalClient(), onDisk); got != connect.CodeFailedPrecondition {
		t.Errorf("a change to a pipeline with no job to replay = %v, want failed precondition", got)
	}
	if got := start(f.evalClient(), &jidokav1.StartEvalRequest{CandidateOnDisk: true, Count: 101}); got != connect.CodeInvalidArgument {
		t.Errorf("a count over 100 = %v, want invalid argument", got)
	}
	// A reload reaches one process, so a process that serves only the API tries no factory directory.
	api := httptest.NewServer(f.server.handler(RoleAPI))
	t.Cleanup(api.Close)
	if got := start(jidokav1connect.NewEvalServiceClient(api.Client(), api.URL+"/api"), onDisk); got != connect.CodeFailedPrecondition {
		t.Errorf("an api process = %v, want failed precondition", got)
	}
	writeFile(t, filepath.Join(f.factoryDir, "pipelines", "legacy.yaml"), "steps: [")
	if got := start(f.evalClient(), onDisk); got != connect.CodeFailedPrecondition {
		t.Errorf("a factory directory that does not load = %v, want failed precondition", got)
	}

	// A control plane started without a configuration file has no factory directory to try.
	plain := newFixture(t)
	if _, err := plain.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(onDisk), plain.token)); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("no configuration file = %v, want failed precondition", err)
	}
}

func TestOnlyAnAdminStartsAnEval(t *testing.T) {
	f := newFixture(t)
	reader, err := f.identity.CreateScopedToken(t.Context(), "ci-read", identity.RoleOperator, identity.ScopeRead, identity.Maker{})
	if err != nil {
		t.Fatal(err)
	}
	// A run token may start jobs, but not run a factory of its own choosing.
	starter, err := f.identity.CreateScopedToken(t.Context(), "ci-run", identity.RoleOperator, identity.ScopeRun, identity.Maker{})
	if err != nil {
		t.Fatal(err)
	}
	start := func(token string, ids ...string) connect.Code {
		_, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: candidateFiles, JobIds: ids}), token))
		return codeOf(err)
	}
	if got := start(""); got != connect.CodeUnauthenticated {
		t.Errorf("StartEval with no token = %v", got)
	}
	if got := start(reader, "j_missing"); got != connect.CodePermissionDenied {
		t.Errorf("StartEval with a read token = %v, want permission denied", got)
	}
	if got := start(starter, "j_missing"); got != connect.CodePermissionDenied {
		t.Errorf("StartEval with a run token = %v, want permission denied", got)
	}
	if got := start(f.token, "j_missing"); got != connect.CodeInvalidArgument {
		t.Errorf("StartEval of an unknown job = %v, want invalid argument", got)
	}
	_, err = f.evalClient().GetEval(t.Context(), withToken(connect.NewRequest(&jidokav1.GetEvalRequest{Eval: "nothing"}), reader))
	if codeOf(err) != connect.CodeNotFound {
		t.Errorf("GetEval of no eval with a read token = %v, want not found", err)
	}
}

// An ordinary job keeps no snapshot, so a blank eval name names no eval.
func TestABlankEvalNameIsNoEval(t *testing.T) {
	f := newFixture(t)
	ordinary := f.assign(t, "ordinary")
	f.finishWithChange(t, ordinary.ID, strings.Repeat("f", 40))
	for _, name := range []string{"", "  "} {
		report, err := f.evalClient().GetEval(t.Context(), withToken(connect.NewRequest(&jidokav1.GetEvalRequest{Eval: name}), f.token))
		if codeOf(err) != connect.CodeNotFound {
			t.Errorf("GetEval(%q) = %+v, %v, want not found", name, report, err)
		}
	}
}
