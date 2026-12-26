package cli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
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

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/factory"
)

func TestTheEvalReportComparesEachJobAndPrintsTheTotals(t *testing.T) {
	cost := func(amount float64) *float64 { return &amount }
	report := &tsunev1.GetEvalResponse{
		Eval: &tsunev1.Eval{
			Name: "9c1e", Jobs: 3, Ended: 2,
			Live:      &tsunev1.EvalTotals{Jobs: 1, Succeeded: 1, MedianRunTime: durationpb.New(12*time.Minute + 30*time.Second), SpendPerJob: cost(1.92)},
			Candidate: &tsunev1.EvalTotals{Jobs: 2, Succeeded: 1, MergeGateAllows: 1, MedianRunTime: durationpb.New(9 * time.Minute), HoldoutPassed: 1, HoldoutCounted: 2},
		},
		Rows: []*tsunev1.EvalComparison{
			{
				Original: &tsunev1.EvalOutcome{JobId: "j_1", State: tsunev1.JobState_JOB_STATE_DONE, Tokens: 48210, Cost: cost(1.92), Change: &tsunev1.EvalChange{Files: 3, Additions: 88, Deletions: 12}},
				Eval:     &tsunev1.EvalOutcome{JobId: "j_2", State: tsunev1.JobState_JOB_STATE_PR_READY, Tokens: 31877, Cost: cost(1.10), Change: &tsunev1.EvalChange{Files: 1, Additions: 61, Deletions: 4}, Holdout: tsunev1.EvalHoldout_EVAL_HOLDOUT_PASSED},
				Trial:    1,
			},
			{
				Original: &tsunev1.EvalOutcome{JobId: "j_1", State: tsunev1.JobState_JOB_STATE_DONE, Tokens: 48210},
				Eval:     &tsunev1.EvalOutcome{JobId: "j_5", State: tsunev1.JobState_JOB_STATE_FAILED, Tokens: 1200, Holdout: tsunev1.EvalHoldout_EVAL_HOLDOUT_FAILED},
				Trial:    2,
			},
			{
				Original: &tsunev1.EvalOutcome{JobId: "j_3"},
				Eval:     &tsunev1.EvalOutcome{JobId: "j_4", State: tsunev1.JobState_JOB_STATE_RUNNING, Tokens: 900},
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
	if code, out := dryRun(); code != 0 || !strings.Contains(out, "The candidate factory in "+candidate+" loads: ") || !strings.Contains(out, " 6 agents and ") || strings.Contains(out, " 0 files in skills/") || !strings.Contains(out, "Started nothing.") {
		t.Fatalf("code = %d, output = %q, want the built-in skills counted", code, out)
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

func TestTheHelpOfEvalStartHidesFolderOnly(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), []string{"eval", "start", "--help"}, strings.NewReader(""), &stdout, &stderr, "test")
	if code != 0 || !strings.Contains(stdout.String(), "--dry-run") || strings.Contains(stdout.String(), "folder-only") {
		t.Fatalf("code = %d, stdout = %q, want the flags without --folder-only", code, stdout.String())
	}
}

func TestAnEvalOfTheFolderOnlyHasNoBuiltInFile(t *testing.T) {
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "candidate/pipelines/default.yaml", "description: Ours.\nsteps:\n  - name: only\n    run: \"true\"\n")
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), []string{"eval", "start", "--dry-run", "--factory", "candidate", "--folder-only"}, strings.NewReader(""), &stdout, &stderr, "test")
	if code != 0 || !strings.Contains(stdout.String(), "loads: 1 pipeline, 0 agents and 0 files in skills/.") {
		t.Fatalf("code = %d, stdout = %q, stderr = %q, want only the pipeline of the folder", code, stdout.String(), stderr.String())
	}
}

type evalStarts struct {
	tsunev1connect.UnimplementedEvalServiceHandler
	files chan map[string]string
}

func (s *evalStarts) StartEval(_ context.Context, request *connect.Request[tsunev1.StartEvalRequest]) (*connect.Response[tsunev1.StartEvalResponse], error) {
	s.files <- request.Msg.FactoryFiles
	return connect.NewResponse(&tsunev1.StartEvalResponse{Eval: "9c1e"}), nil
}

func TestAnEvalSendsTheFilesInEffectAndNotOnlyTheFolder(t *testing.T) {
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "candidate/prompts/rules.md", "Our rules.\n")
	starts := &evalStarts{files: make(chan map[string]string, 1)}
	path, handler := tsunev1connect.NewEvalServiceHandler(starts)
	mux := http.NewServeMux()
	mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	plane := httptest.NewServer(mux)
	t.Cleanup(plane.Close)

	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"eval", "start", "--factory", "candidate", "--url", plane.URL, "--token", "operator", "j_1"}, strings.NewReader(""), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	files := <-starts.files
	want, err := fs.ReadFile(factory.Shipped(), "pipelines/default.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if files["prompts/rules.md"] != "Our rules.\n" || files["pipelines/default.yaml"] != string(want) {
		t.Fatalf("the command sent %d files with the rules %q, want the person's rules over the built-in files", len(files), files["prompts/rules.md"])
	}
}

func TestAnEvalIsGoingWhileAnEvalJobIsQueuedOrRunning(t *testing.T) {
	with := func(state tsunev1.JobState) *tsunev1.GetEvalResponse {
		return &tsunev1.GetEvalResponse{Rows: []*tsunev1.EvalComparison{{Original: &tsunev1.EvalOutcome{}, Eval: &tsunev1.EvalOutcome{State: state}}}}
	}
	for state, going := range map[tsunev1.JobState]bool{
		tsunev1.JobState_JOB_STATE_QUEUED:   true,
		tsunev1.JobState_JOB_STATE_RUNNING:  true,
		tsunev1.JobState_JOB_STATE_WAITING:  false,
		tsunev1.JobState_JOB_STATE_PR_READY: false,
		tsunev1.JobState_JOB_STATE_FAILED:   false,
	} {
		if got := evalGoing(with(state)); got != going {
			t.Errorf("evalGoing with an eval job %s = %v, want %v", state, got, going)
		}
	}
}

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

func TestAWaitEndsOnAFailureItCannotWaitOut(t *testing.T) {
	refusedLook := func(context.Context) (*tsunev1.GetEvalResponse, error) {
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

func TestAWaitAsksForTheRevisionAgainBeforeEachLook(t *testing.T) {
	needsANewerClient := atRevision(revision.Side{Revision: clientRevision.Revision + 2, OldestAccepted: clientRevision.Revision + 1})
	restarting := getServer(func() (*tsunev1.GetServerResponse, error) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("restarting"))
	})
	for name, test := range map[string]struct {
		second  getServer
		fails   bool
		says    string
		retries int
	}{
		"the server restarts":                      {restarting, false, "the control plane did not answer, so asking again", 1},
		"the server restarts as one that is newer": {needsANewerClient, true, "update the client", 0},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			plane := serveEvalLooksFrom(t, func() (*tsunev1.GetServerResponse, error) {
				if asked.Add(1) == 2 {
					return test.second()
				}
				return atRevision(clientRevision)()
			}, evalGoingLook, evalDoneLook)

			code, _, stderr := waitForEval(t, plane.URL)

			if (code != 0) != test.fails || !strings.Contains(stderr, test.says) || strings.Count(stderr, "asking again") != test.retries {
				t.Fatalf("code = %d, stderr = %q; want a failure = %v, %q and %d retries", code, stderr, test.fails, test.says, test.retries)
			}
		})
	}
}

type evalLook func(context.Context) (*tsunev1.GetEvalResponse, error)

func evalWith(state tsunev1.JobState) *tsunev1.GetEvalResponse {
	return &tsunev1.GetEvalResponse{
		Eval: &tsunev1.Eval{Name: "9c1e", Jobs: 1, Live: &tsunev1.EvalTotals{}, Candidate: &tsunev1.EvalTotals{}},
		Rows: []*tsunev1.EvalComparison{{
			Original: &tsunev1.EvalOutcome{JobId: "j_1", State: tsunev1.JobState_JOB_STATE_DONE},
			Eval:     &tsunev1.EvalOutcome{JobId: "j_2", State: state},
			Trial:    1,
		}},
	}
}

func evalGoingLook(context.Context) (*tsunev1.GetEvalResponse, error) {
	return evalWith(tsunev1.JobState_JOB_STATE_RUNNING), nil
}

func evalDoneLook(context.Context) (*tsunev1.GetEvalResponse, error) {
	return evalWith(tsunev1.JobState_JOB_STATE_PR_READY), nil
}

func unavailableLook(context.Context) (*tsunev1.GetEvalResponse, error) {
	return nil, connect.NewError(connect.CodeUnavailable, errors.New("restarting"))
}

func hungLook(ctx context.Context) (*tsunev1.GetEvalResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

type evalLooks struct {
	tsunev1connect.UnimplementedEvalServiceHandler
	*httptest.Server
	looks []evalLook
	asked atomic.Int32
}

func (s *evalLooks) GetEval(ctx context.Context, _ *connect.Request[tsunev1.GetEvalRequest]) (*connect.Response[tsunev1.GetEvalResponse], error) {
	look := s.looks[min(int(s.asked.Add(1)), len(s.looks))-1]
	report, err := look(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(report), nil
}

func serveEvalLooks(t *testing.T, looks ...evalLook) *evalLooks {
	return serveEvalLooksFrom(t, atRevision(clientRevision), looks...)
}

func serveEvalLooksFrom(t *testing.T, server getServer, looks ...evalLook) *evalLooks {
	interval, timeout := evalPollInterval, operatorCallTimeout
	evalPollInterval, operatorCallTimeout = time.Millisecond, 250*time.Millisecond
	t.Cleanup(func() { evalPollInterval, operatorCallTimeout = interval, timeout })

	plane := &evalLooks{looks: looks}
	path, handler := tsunev1connect.NewEvalServiceHandler(plane)
	plane.Server = serveAPI(t, server, path, handler)
	return plane
}

func waitForEval(t *testing.T, url string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Execute(t.Context(), []string{"eval", "report", "--wait", "--url", url, "--token", "operator", "9c1e"}, strings.NewReader(""), &out, &errOut, "test")
	return code, out.String(), errOut.String()
}
