package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
)

// The totals are the control plane's, each a fraction of its own side's jobs,
// not a sum of the rows printed.
func TestTheEvalReportComparesEachJobAndPrintsTheTotals(t *testing.T) {
	cost := func(amount float64) *float64 { return &amount }
	report := &jidokav1.GetEvalResponse{
		Eval: &jidokav1.Eval{
			Name: "9c1e", Jobs: 3, Ended: 2,
			Live:      &jidokav1.EvalTotals{Jobs: 1, Succeeded: 1, MedianRunTime: durationpb.New(12*time.Minute + 30*time.Second), SpendPerJob: cost(1.92)},
			Candidate: &jidokav1.EvalTotals{Jobs: 2, Succeeded: 1, MergeGateAllows: 1, MedianRunTime: durationpb.New(9 * time.Minute), HoldoutPassed: 1, HoldoutCounted: 2},
		},
		Rows: []*jidokav1.EvalComparison{
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_1", State: jidokav1.JobState_JOB_STATE_DONE, Tokens: 48210, Cost: cost(1.92), Change: &jidokav1.EvalChange{Files: 3, Additions: 88, Deletions: 12}},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_2", State: jidokav1.JobState_JOB_STATE_PR_READY, Tokens: 31877, Cost: cost(1.10), Change: &jidokav1.EvalChange{Files: 1, Additions: 61, Deletions: 4}, Holdout: jidokav1.EvalHoldout_EVAL_HOLDOUT_PASSED},
				Trial:    1,
			},
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_1", State: jidokav1.JobState_JOB_STATE_DONE, Tokens: 48210},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_5", State: jidokav1.JobState_JOB_STATE_FAILED, Tokens: 1200, Holdout: jidokav1.EvalHoldout_EVAL_HOLDOUT_FAILED},
				Trial:    2,
			},
			{
				Original: &jidokav1.EvalOutcome{JobId: "j_3"},
				Eval:     &jidokav1.EvalOutcome{JobId: "j_4", State: jidokav1.JobState_JOB_STATE_RUNNING, Tokens: 900},
				Trial:    1,
			},
		},
	}
	var out bytes.Buffer
	printEvalReport(&out, report)
	for _, want := range []string{
		"Eval 9c1e: 3 eval jobs, 2 ended",
		"JOB   TRIAL   EVAL JOB",
		"j_1   1       j_2", "j_1   2       j_5", "j_3   1       j_4",
		"done → pr_ready", "48210 → 31877", "$1.92 → $1.10", "+88 -12 in 3 files → +61 -4 in 1 file",
		"done → failed", "deleted → running", "0 → 900", "- → -",
		"Live factory (1 job) → candidate (2 eval jobs that ended):",
		"Succeeded               1/1 → 1/2",
		"Merge gate allows       0/1 → 1/2",
		"Median run time         12m30s → 9m0s",
		"Spend per job           $1.92 → -",
		"Held-out tests passed   - → 1/2",
		"+61 -4 in 1 file   passed", "- → -                                   failed",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, out.String())
		}
	}
}

// A dry run checks the candidate as jidoka eval start does and reaches no
// control plane, so a script can prove the factories it builds load.
func TestADryRunChecksTheCandidateAndStartsNothing(t *testing.T) {
	candidate := filepath.Join(t.TempDir(), "factory")
	if err := os.CopyFS(candidate, os.DirFS("../../examples/factory")); err != nil {
		t.Fatal(err)
	}
	dryRun := func() (int, string) {
		var stdout, stderr bytes.Buffer
		code := Execute(t.Context(), []string{"eval", "start", "--dry-run", "--factory", candidate, "--url", "http://127.0.0.1:1", "j_1"}, strings.NewReader(""), &stdout, &stderr, "test")
		return code, stdout.String() + stderr.String()
	}
	if code, out := dryRun(); code != 0 || !strings.Contains(out, "The candidate factory in "+candidate+" loads: 3 pipelines, 7 agents and 0 files in skills/. Started nothing.") {
		t.Fatalf("code = %d, output = %q", code, out)
	}
	skill := filepath.Join(candidate, "skills", "core")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: core\ndescription: The router.\n---\nSee [Gone](references/gone.md).\n"
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := dryRun(); code == 0 || !strings.Contains(out, "references/gone.md") {
		t.Fatalf("a skill that links to nothing: code = %d, output = %q, want it refused", code, out)
	}
}

func TestAnEvalIsGoingWhileAnEvalJobIsQueuedOrRunning(t *testing.T) {
	with := func(state jidokav1.JobState) *jidokav1.GetEvalResponse {
		return &jidokav1.GetEvalResponse{Rows: []*jidokav1.EvalComparison{{Original: &jidokav1.EvalOutcome{}, Eval: &jidokav1.EvalOutcome{State: state}}}}
	}
	for state, going := range map[jidokav1.JobState]bool{
		jidokav1.JobState_JOB_STATE_QUEUED:   true,
		jidokav1.JobState_JOB_STATE_RUNNING:  true,
		jidokav1.JobState_JOB_STATE_WAITING:  false,
		jidokav1.JobState_JOB_STATE_PR_READY: false,
		jidokav1.JobState_JOB_STATE_FAILED:   false,
	} {
		if got := evalGoing(with(state)); got != going {
			t.Errorf("evalGoing with an eval job %s = %v, want %v", state, got, going)
		}
	}
}

// A wait of hours outlasts a control plane that is slow or down for a moment:
// once it has answered, a look it does not answer is asked again.
func TestAWaitAsksAgainWhenTheControlPlaneDoesNotAnswer(t *testing.T) {
	plane := serveEvalLooks(t, evalGoingLook, unavailableLook, hungLook, evalDoneLook)

	code, stdout, stderr := waitForEval(t, plane.URL)

	if code != 0 || !strings.Contains(stdout, "done → pr_ready") {
		t.Fatalf("code = %d, stdout = %q, stderr = %q; want the report of the eval done", code, stdout, stderr)
	}
	if got := strings.Count(stderr, "the control plane did not answer, so asking again"); got != 2 {
		t.Errorf("stderr names %d retries, want 2:\n%s", got, stderr)
	}
	if got := plane.asked.Load(); got != 4 {
		t.Errorf("the control plane was asked %d times, want 4", got)
	}
}

// A first look that fails is more likely a wrong URL or token than a busy
// control plane, and a refusal does not change by asking again, so both end the
// wait at once.
func TestAWaitEndsOnAFailureItCannotWaitOut(t *testing.T) {
	refusedLook := func(context.Context) (*jidokav1.GetEvalResponse, error) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("an operator token is needed"))
	}
	for name, test := range map[string]struct {
		looks []evalLook
		want  string
	}{
		"the first look is not answered": {[]evalLook{unavailableLook, evalDoneLook}, "could not reach control plane"},
		"a look is refused":              {[]evalLook{evalGoingLook, refusedLook, evalDoneLook}, "an operator token is needed"},
	} {
		t.Run(name, func(t *testing.T) {
			plane := serveEvalLooks(t, test.looks...)

			code, _, stderr := waitForEval(t, plane.URL)

			if code == 0 || !strings.Contains(stderr, test.want) || strings.Contains(stderr, "asking again") {
				t.Fatalf("code = %d, stderr = %q; want it to end with %q and ask nothing again", code, stderr, test.want)
			}
			if got, want := plane.asked.Load(), int32(len(test.looks)-1); got != want {
				t.Errorf("the control plane was asked %d times, want %d", got, want)
			}
		})
	}
}

// evalLook is what the control plane answers to one GetEval.
type evalLook func(context.Context) (*jidokav1.GetEvalResponse, error)

func evalWith(state jidokav1.JobState) *jidokav1.GetEvalResponse {
	return &jidokav1.GetEvalResponse{
		Eval: &jidokav1.Eval{Name: "9c1e", Jobs: 1, Live: &jidokav1.EvalTotals{}, Candidate: &jidokav1.EvalTotals{}},
		Rows: []*jidokav1.EvalComparison{{
			Original: &jidokav1.EvalOutcome{JobId: "j_1", State: jidokav1.JobState_JOB_STATE_DONE},
			Eval:     &jidokav1.EvalOutcome{JobId: "j_2", State: state},
			Trial:    1,
		}},
	}
}

func evalGoingLook(context.Context) (*jidokav1.GetEvalResponse, error) {
	return evalWith(jidokav1.JobState_JOB_STATE_RUNNING), nil
}

func evalDoneLook(context.Context) (*jidokav1.GetEvalResponse, error) {
	return evalWith(jidokav1.JobState_JOB_STATE_PR_READY), nil
}

func unavailableLook(context.Context) (*jidokav1.GetEvalResponse, error) {
	return nil, connect.NewError(connect.CodeUnavailable, errors.New("restarting"))
}

// hungLook answers only after the command has stopped waiting for it.
func hungLook(ctx context.Context) (*jidokav1.GetEvalResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

type evalLooks struct {
	jidokav1connect.UnimplementedEvalServiceHandler
	*httptest.Server
	looks []evalLook
	asked atomic.Int32
}

func (s *evalLooks) GetEval(ctx context.Context, _ *connect.Request[jidokav1.GetEvalRequest]) (*connect.Response[jidokav1.GetEvalResponse], error) {
	look := s.looks[min(int(s.asked.Add(1)), len(s.looks))-1]
	report, err := look(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(report), nil
}

// serveEvalLooks serves EvalService as a control plane does, answering each
// GetEval with the next of looks and every later one with the last. A wait
// asks it again at once and gives up on a call within a moment.
func serveEvalLooks(t *testing.T, looks ...evalLook) *evalLooks {
	interval, timeout := evalPollInterval, operatorCallTimeout
	evalPollInterval, operatorCallTimeout = time.Millisecond, 250*time.Millisecond
	t.Cleanup(func() { evalPollInterval, operatorCallTimeout = interval, timeout })

	plane := &evalLooks{looks: looks}
	path, handler := jidokav1connect.NewEvalServiceHandler(plane)
	mux := http.NewServeMux()
	mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	plane.Server = httptest.NewServer(mux)
	t.Cleanup(plane.Close)
	return plane
}

func waitForEval(t *testing.T, url string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Execute(t.Context(), []string{"eval", "report", "--wait", "--url", url, "--token", "operator", "9c1e"}, strings.NewReader(""), &out, &errOut, "test")
	return code, out.String(), errOut.String()
}
