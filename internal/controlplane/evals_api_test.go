package controlplane

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func (f *fixture) evalClient() jidokav1connect.EvalServiceClient {
	return jidokav1connect.NewEvalServiceClient(f.http.Client(), f.http.URL+"/api")
}

var candidateFiles = map[string]string{"pipelines/default.yaml": "description: The candidate.\nsteps:\n  - name: work\n    run: candidate.sh\n"}

// finishWithChange runs the job f queued to its end, through the runner route, with a run
// that measured its change from base.
func (f *fixture) finishWithChange(t *testing.T, base string) {
	t.Helper()
	if err := f.server.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	run, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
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
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/complete", f.token, completion); response.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", response.StatusCode, body)
	}
}

func TestAnEvalStartsReplaysAndReportsThem(t *testing.T) {
	f := newFixture(t)
	base := strings.Repeat("f", 40)
	original := f.assign(t, "eval-original")
	f.finishWithChange(t, base)

	started, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: candidateFiles, JobIds: []string{original.ID}}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	if started.Msg.Eval == "" || len(started.Msg.Jobs) != 1 || started.Msg.Jobs[0].OriginalJobId != original.ID {
		t.Fatalf("started = %+v", started.Msg)
	}
	replay, err := f.store.Job(t.Context(), started.Msg.Jobs[0].EvalJobId)
	if err != nil || !replay.Eval || replay.BaseSHA != base {
		t.Fatalf("eval job = %+v, err = %v", replay, err)
	}

	report, err := f.evalClient().GetEval(t.Context(), withToken(connect.NewRequest(&jidokav1.GetEvalRequest{Eval: started.Msg.Eval}), f.token))
	if err != nil || len(report.Msg.Rows) != 1 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	row := report.Msg.Rows[0]
	if got := row.Original; got.JobId != original.ID || got.State != jidokav1.JobState_JOB_STATE_DONE || got.Tokens != 700 ||
		got.Change.GetBaseSha() != base || got.Change.GetFiles() != 2 || got.Change.GetAdditions() != 30 || got.Change.GetDeletions() != 5 {
		t.Fatalf("original = %+v", got)
	}
	if got := row.Eval; got.JobId != replay.ID || got.State != jidokav1.JobState_JOB_STATE_QUEUED || got.Change != nil || got.Cost != nil {
		t.Fatalf("eval = %+v", got)
	}
}

func TestOnlyAnAdminStartsAnEval(t *testing.T) {
	f := newFixture(t)
	reader, err := f.identity.CreateScopedToken(t.Context(), "ci-read", identity.RoleOperator, identity.ScopeRead)
	if err != nil {
		t.Fatal(err)
	}
	// A run token may start jobs, but not run a factory of its own choosing.
	starter, err := f.identity.CreateScopedToken(t.Context(), "ci-run", identity.RoleOperator, identity.ScopeRun)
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
	f.assign(t, "ordinary")
	f.finishWithChange(t, strings.Repeat("f", 40))
	for _, name := range []string{"", "  "} {
		report, err := f.evalClient().GetEval(t.Context(), withToken(connect.NewRequest(&jidokav1.GetEvalRequest{Eval: name}), f.token))
		if codeOf(err) != connect.CodeNotFound {
			t.Errorf("GetEval(%q) = %+v, %v, want not found", name, report, err)
		}
	}
}
