package controlplane_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runs"
)

const legacyPipeline = "description: Legacy.\nsteps:\n  - name: legacy-step\n    run: echo legacy-run\n"

func candidate(description string) map[string]string {
	return map[string]string{"pipelines/default.yaml": "description: " + description + "\nsteps:\n  - name: work\n    run: candidate.sh\n"}
}

func startEval(t *testing.T, p *planetest.Plane, request *tsunev1.StartEvalRequest) (*tsunev1.StartEvalResponse, error) {
	t.Helper()
	return planetest.Call(t, p.Operator.Evals.StartEval, request)
}

func getEval(t *testing.T, by *planetest.Client, name string) (*tsunev1.GetEvalResponse, error) {
	t.Helper()
	return planetest.Call(t, by.Evals.GetEval, &tsunev1.GetEvalRequest{Eval: name})
}

func changesCode(t *testing.T, p *planetest.Plane, runner *planetest.Runner, key, pipeline, base string) string {
	t.Helper()
	request := planetest.NewJob(key)
	request.Pipeline = pipeline
	job := p.StartJob(t, request)
	completion := planetest.Succeeded("Done.")
	completion.Report.Outcome = runnerv1.OutcomeNoChange
	completion.Tokens, completion.Change = new(int64(700)), &runnerv1.Change{BaseSHA: base, Files: 2, Additions: 30, Deletions: 5}
	runner.Complete(t, runner.Next(t).RunID, completion)
	return p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE).Job.Id
}

func TestAnEvalStartsReplaysAndReportsThem(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	base := strings.Repeat("f", 40)
	original := changesCode(t, p, runner, "eval-original", "", base)

	started, err := startEval(t, p, &tsunev1.StartEvalRequest{FactoryFiles: candidate("The candidate."), JobIds: []string{original}, Trials: 2})
	if err != nil {
		t.Fatal(err)
	}
	if started.Eval == "" || len(started.Jobs) != 2 || started.Jobs[0].OriginalJobId != original || started.Jobs[0].Trial != 1 || started.Jobs[1].Trial != 2 {
		t.Fatalf("started = %+v, want 2 trials of the job", started)
	}
	replay := started.Jobs[0].EvalJobId

	report, err := getEval(t, p.Operator, started.Eval)
	if err != nil || len(report.Rows) != 2 || report.Rows[1].Trial != 2 {
		t.Fatalf("report = %+v, err = %v, want a row for each trial", report, err)
	}
	if got := report.Eval; got.GetName() != started.Eval || got.GetJobs() != 2 || got.GetEnded() != 0 || got.GetLive().GetJobs() != 0 || got.GetCandidate().GetJobs() != 0 {
		t.Fatalf("eval = %+v, want two eval jobs, still queued, so no totals yet", got)
	}
	row := report.Rows[0]
	if row.Trial != 1 {
		t.Fatalf("the first row is trial %d, want 1", row.Trial)
	}
	if got := row.Original; got.JobId != original || got.State != tsunev1.JobState_JOB_STATE_DONE || got.Tokens != 700 || got.RunTime == nil ||
		got.Change.GetBaseSha() != base || got.Change.GetFiles() != 2 || got.Change.GetAdditions() != 30 || got.Change.GetDeletions() != 5 {
		t.Fatalf("original = %+v", got)
	}
	if got := row.Eval; got.JobId != replay || got.State != tsunev1.JobState_JOB_STATE_QUEUED || got.Change != nil || got.Cost != nil || got.RunTime != nil {
		t.Fatalf("eval = %+v", got)
	}

	for range started.Jobs {
		run := runner.Next(t)
		if run.JobID != replay && run.JobID != started.Jobs[1].EvalJobId || run.BaseSHA != base || run.Steps[0].Run != "candidate.sh" {
			t.Fatalf("run = %+v, want a replay of the candidate from the commit of the original", run)
		}
		runner.Complete(t, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1", FailedStep: "work"})
	}
}

func TestEvalsCompareOverTheJobsBothReplayed(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	original := changesCode(t, p, p.NewRunner(t, "runner-1"), "eval-original", "", strings.Repeat("f", 40))
	start := func(description string) string {
		started, err := startEval(t, p, &tsunev1.StartEvalRequest{FactoryFiles: candidate(description), JobIds: []string{original}, Trials: 2})
		if err != nil {
			t.Fatal(err)
		}
		return started.Eval
	}
	router, baseline := start("The router."), start("The baseline.")
	reader := p.HostToken(t, "ci-read", identity.ScopeRead)
	compare := func(names ...string) (*tsunev1.CompareEvalsResponse, error) {
		return planetest.Call(t, reader.Evals.CompareEvals, &tsunev1.CompareEvalsRequest{Evals: names})
	}

	compared, err := compare(router, baseline)
	if err != nil || len(compared.JobIds) != 1 || compared.JobIds[0] != original || len(compared.Evals) != 2 || compared.Evals[0].Name != router {
		t.Fatalf("compared = %+v, err = %v", compared, err)
	}
	if trials := compared.Evals[1].Trials; len(trials) != 2 || trials[1].Trial != 2 || trials[1].Jobs != 1 || trials[1].Ended != 0 {
		t.Fatalf("baseline's trials = %+v, want 2 trials of one queued eval job", trials)
	}
	if verdicts := compared.Verdicts; len(verdicts) != 1 || verdicts[0].A != router || verdicts[0].B != baseline || verdicts[0].Better != "" ||
		verdicts[0].JudgedBy != tsunev1.EvalJudgedBy_EVAL_JUDGED_BY_MERGE_GATE {
		t.Fatalf("verdicts = %+v, want a tie by the merge gate, since neither ran held-out tests", verdicts)
	}
	for name, names := range map[string][]string{"one eval": {router}, "an eval named twice": {router, " " + router}} {
		if _, err := compare(names...); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want invalid argument", name, err)
		}
	}
	if _, err := compare(router, "nothing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("an unknown eval: err = %v, want not found", err)
	}
}

func TestAnEvalOfTheFactoryDirectoryReplaysTheJobsOfThePipelinesItChanges(t *testing.T) {
	files := newFactoryFiles(t)
	files.write(t, "pipelines/legacy.yaml", legacyPipeline)
	p := files.start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	base := strings.Repeat("a", 40)
	touched := changesCode(t, p, runner, "default", "default", base)
	changesCode(t, p, runner, "legacy", "legacy", base)
	files.write(t, "pipelines/default.yaml", "description: Default v2.\nsteps:\n  - name: work\n    run: echo new-step\n")

	started, err := startEval(t, p, &tsunev1.StartEvalRequest{CandidateOnDisk: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(started.Jobs) != 1 || started.Jobs[0].OriginalJobId != touched {
		t.Fatalf("started = %+v, want the default pipeline's job alone", started)
	}
	report, err := getEval(t, p.Operator, started.Eval)
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Eval; got.GetName() != started.Eval || got.GetJobs() != 1 || got.GetEnded() != 0 || got.GetStartedBy() != planetest.OperatorName || got.GetStartedAt() == nil {
		t.Fatalf("eval = %+v", got)
	}
	evals := planetest.Must(t, p.Operator.Evals.ListEvals, &tsunev1.ListEvalsRequest{}).Evals
	if len(evals) != 1 || evals[0].GetName() != started.Eval || evals[0].GetJobs() != 1 {
		t.Fatalf("evals = %+v", evals)
	}
}

func TestAnEvalOfTheFactoryDirectoryNeedsAChangeItCanTry(t *testing.T) {
	files := newFactoryFiles(t)
	files.write(t, "pipelines/legacy.yaml", legacyPipeline)
	p := files.start(t, planetest.Options{})
	refused := func(name string, p *planetest.Plane, request *tsunev1.StartEvalRequest, want connect.Code) {
		t.Helper()
		if _, err := startEval(t, p, request); planetest.CodeOf(err) != want {
			t.Errorf("%s = %v, want %v", name, err, want)
		}
	}
	onDisk := &tsunev1.StartEvalRequest{CandidateOnDisk: true}
	refused("an unchanged factory directory", p, onDisk, connect.CodeFailedPrecondition)
	refused("files sent with candidate_on_disk", p, &tsunev1.StartEvalRequest{CandidateOnDisk: true, FactoryFiles: candidate("The candidate.")}, connect.CodeInvalidArgument)

	files.write(t, "pipelines/legacy.yaml", "description: Legacy v2.\nsteps:\n  - name: legacy-step\n    run: echo legacy-run-2\n")
	refused("a change to a pipeline with no job to replay", p, onDisk, connect.CodeFailedPrecondition)
	refused("a count over 100", p, &tsunev1.StartEvalRequest{CandidateOnDisk: true, Count: 101}, connect.CodeInvalidArgument)
	refused("an api process", p.As(t, controlplane.RoleAPI), onDisk, connect.CodeFailedPrecondition)
	files.write(t, "pipelines/legacy.yaml", "steps: [")
	refused("a factory directory that does not load", p, onDisk, connect.CodeFailedPrecondition)
	refused("no configuration file", p.Beside(t, planetest.Options{}), onDisk, connect.CodeFailedPrecondition)
}

func TestAnEvalNeedsJobsThatAreThere(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if _, err := startEval(t, p, &tsunev1.StartEvalRequest{FactoryFiles: candidate("The candidate."), JobIds: []string{"j_missing"}}); planetest.CodeOf(err) != connect.CodeNotFound || !strings.Contains(err.Error(), "j_missing") {
		t.Errorf("StartEval of an unknown job = %v, want not found with the name of the job", err)
	}
	if _, err := getEval(t, p.HostToken(t, "ci-read", identity.ScopeRead), "nothing"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetEval of no eval with a read token = %v, want not found", err)
	}
}

func TestABlankEvalNameIsNoEval(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	changesCode(t, p, p.NewRunner(t, "runner-1"), "ordinary", "", strings.Repeat("f", 40))
	for _, name := range []string{"", "  "} {
		if report, err := getEval(t, p.Operator, name); planetest.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("GetEval(%q) = %+v, %v, want not found", name, report, err)
		}
	}
}
