package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func (s *system) startJob(t *testing.T, key, pipeline string) jobstore.Job {
	t.Helper()
	created := s.createPromptJob(t, key, pipeline, "Add a thing\n\nTHE REQUEST")
	job, err := s.store.Job(t.Context(), created.Id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func gatedFactory(output, gate string) func(t *testing.T, directory string) {
	return func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "gated.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: checkout
    run: gh repo clone "$JIDOKA_REPO" . -- --quiet
  - name: before
    run: echo before >> %[1]s/steps
  - name: approve
    gate:
      message: Go on?
%[2]s
  - name: after
    run: echo after >> %[1]s/steps
`, output, gate), 0o600)
	}
}

func startGated(t *testing.T, gate string) (*system, jobstore.Job) {
	t.Helper()
	output := t.TempDir()
	s := startWith(t, options{factory: gatedFactory(output, gate)})
	s.output = output
	job := s.startJob(t, "api:gated", "gated")
	s.waitForState(t, job.ID, jobs.Waiting)
	return s, job
}

func TestAnApprovedGateRunsTheRestOfThePipeline(t *testing.T) {
	s, job := startGated(t, "")
	if _, err := s.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&jidokav1.ApproveGateRequest{JobId: job.ID}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Done)
	if steps := s.read(t, "steps"); steps != "before\nafter\n" {
		t.Fatalf("steps = %q", steps)
	}
	history, err := s.store.RunsOf(t.Context(), job.ID)
	if err != nil || len(history) != 2 || history[0].Status != runs.Waiting || history[1].Status != runs.Succeeded || history[1].ResumeFromStep != "after" {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
}

func TestADeniedGateCancelsTheJob(t *testing.T) {
	s, job := startGated(t, "")
	if _, err := s.jobClient().DenyGate(t.Context(), withToken(connect.NewRequest(&jidokav1.DenyGateRequest{JobId: job.ID, Reason: "Not now."}), s.token)); err != nil {
		t.Fatal(err)
	}
	denied := s.waitForState(t, job.ID, jobs.Cancelled)
	if denied.Gate == nil || denied.Gate.Decision != jobs.Denied {
		t.Fatalf("gate = %+v", denied.Gate)
	}
	if history, err := s.store.RunsOf(t.Context(), job.ID); err != nil || len(history) != 1 {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
}

func TestAJobSentBackFromItsGateFixesItsOwnWorkAndReachesTheGateAgain(t *testing.T) {
	output := t.TempDir()
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "reviewed.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: checkout
    run: gh repo clone "$JIDOKA_REPO" . -- --quiet
  - name: plan
    run: echo plan >> %[1]s/steps
  - name: implement
    run: |
      echo implement >> %[1]s/steps
      if grep -q "Sent back gate" "$JIDOKA_DIR/prompt.md"; then
        cp "$JIDOKA_DIR/prompt.md" %[1]s/second-prompt
        cat greeting.txt draft.txt > %[1]s/kept
        echo hello > greeting.txt
      else
        printf 'helo\n' > greeting.txt
        git add greeting.txt
        git -c user.name=Job -c user.email=job@example.com commit --quiet -m "Add a greeting"
        echo rough > draft.txt
      fi
  - name: approve
    gate:
      message: Go on?
      send_back_to: implement
  - name: after
    run: cat greeting.txt >> %[1]s/steps
`, output), 0o600)
	}})
	s.output = output
	job := s.startJob(t, "api:reviewed", "reviewed")
	s.waitForState(t, job.ID, jobs.Waiting)
	change := func() *jidokav1.GetGateChangeResponse {
		t.Helper()
		response, err := s.jobClient().GetGateChange(t.Context(), withToken(connect.NewRequest(&jidokav1.GetGateChangeRequest{JobId: job.ID}), s.token))
		if err != nil {
			t.Fatal(err)
		}
		return response.Msg
	}
	first := change()
	if len(first.Commits) != 1 || first.Commits[0].Subject != "Add a greeting" || first.Commits[0].Files[0].Path != "greeting.txt" ||
		len(first.Uncommitted) != 1 || first.Uncommitted[0].Path != "draft.txt" {
		t.Fatalf("change = %v", first)
	}

	sent, err := s.jobClient().SendBackGate(t.Context(), withToken(connect.NewRequest(&jidokav1.SendBackGateRequest{
		JobId: job.ID, Message: "Almost.", RunId: first.RunId,
		Comments: []*jidokav1.LineComment{
			{Commit: first.Commits[0].Sha, Path: "greeting.txt", Line: 1, Body: "Fix the spelling."},
			{Path: "draft.txt", Line: 1, Body: "Is this needed?"},
		},
	}), s.token))
	if err != nil || sent.Msg.Job.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_SENT_BACK {
		t.Fatalf("SendBackGate = %v, %v", sent, err)
	}
	eventually(t, "the job to reach its gate again", func() bool {
		history, err := s.store.RunsOf(t.Context(), job.ID)
		return err == nil && len(history) == 2 && history[1].Status == runs.Waiting
	})
	s.waitForState(t, job.ID, jobs.Waiting)
	if kept := s.read(t, "kept"); kept != "helo\nrough\n" {
		t.Fatalf("the second run started with %q, want the first run's work", kept)
	}
	prompt := s.read(t, "second-prompt")
	for _, want := range []string{
		`Sent back gate "approve" to step "implement": Almost.`,
		"greeting.txt, line 1, in commit " + first.Commits[0].Sha[:12] + ":\n> helo\nFix the spelling.",
		"draft.txt, line 1, not committed:\n> rough\nIs this needed?",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt = %s\nwant %q in it", prompt, want)
		}
	}
	second := change()
	if second.RunId == first.RunId || len(second.Commits) != 1 || len(second.Uncommitted) != 2 {
		t.Fatalf("the change after the fix = %v", second)
	}

	if _, err := s.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&jidokav1.ApproveGateRequest{JobId: job.ID}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Done)
	if steps := s.read(t, "steps"); steps != "plan\nimplement\nimplement\nhello\n" {
		t.Fatalf("steps = %q, want plan once and the fixed greeting", steps)
	}
}

func TestAGateThatNobodyAnswersTimesOut(t *testing.T) {
	s, job := startGated(t, "      timeout: 1s")
	timedOut := s.waitForState(t, job.ID, jobs.Cancelled)
	if timedOut.Gate == nil || timedOut.Gate.Decision != jobs.TimedOut {
		t.Fatalf("gate = %+v", timedOut.Gate)
	}
	if steps := s.read(t, "steps"); steps != "before\n" {
		t.Fatalf("steps = %q", steps)
	}
}

func TestCancellingAJobEndsItAndItsRun(t *testing.T) {
	output := t.TempDir()
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "slow.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: wait
    run: touch %[1]s/started; while [ ! -f %[1]s/release ]; do sleep 0.05; done
`, output), 0o600)
	}})
	job := s.startJob(t, "api:slow", "slow")
	eventually(t, "the step to start", func() bool {
		_, err := os.Stat(filepath.Join(output, "started"))
		return err == nil
	})
	if _, err := s.jobClient().CancelJob(t.Context(), withToken(connect.NewRequest(&jidokav1.CancelJobRequest{JobId: job.ID}), s.token)); err != nil {
		t.Fatal(err)
	}
	s.waitForState(t, job.ID, jobs.Cancelled)
	// The step ends before the runner's next heartbeat would stop it.
	writeFile(t, filepath.Join(output, "release"), "", 0o600)
	eventually(t, "the run to end cancelled", func() bool {
		history, err := s.store.RunsOf(t.Context(), job.ID)
		return err == nil && len(history) == 1 && history[0].Status == runs.Cancelled
	})
}

func TestAFailedRunIsRetriedAfterItsBackoff(t *testing.T) {
	output := t.TempDir()
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "flaky.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
retry:
  run_failed: { retries: 1, backoff: 1s }
steps:
  - name: flaky
    run: test -f %[1]s/failed || { touch %[1]s/failed; exit 1; }
`, output), 0o600)
	}})
	job := s.startJob(t, "api:flaky", "flaky")
	s.waitForState(t, job.ID, jobs.Done)
	history, err := s.store.RunsOf(t.Context(), job.ID)
	if err != nil || len(history) != 2 || history[0].Status != runs.Failed || history[1].Status != runs.Succeeded {
		t.Fatalf("runs = %+v, err = %v; want a failed run and its retry", history, err)
	}
	if waited := history[1].StartedAt.Sub(*history[0].EndedAt); waited < time.Second {
		t.Fatalf("the retry started %s after the failed run ended, before its 1s backoff", waited)
	}
}
