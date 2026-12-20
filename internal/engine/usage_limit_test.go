package engine

import (
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// A run that a usage limit stopped at work keeps the job active. No runner gets
// its run until the limit resets, and the job says why it waits. Then it
// resumes at work from the checkpoint the run saved there, with the run timeout
// that was left.
func TestAJobWaitsOutAUsageLimitAndResumesAtTheStep(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	later(e, 10*time.Minute)
	resets := e.now().Add(2 * time.Hour)
	complete(t, e, run.RunID, runnerv1.Completion{
		State: string(runs.Failed), Error: "step work: exit status 75", FailedStep: "work",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "work", HeadSHA: "deadbeef"},
		UsageLimit: &runnerv1.UsageLimit{Harness: "claude", Kind: "five_hour", ResetsAt: resets, Source: runnerv1.LimitFromEvent},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "work", Kind: "step", State: "failed"},
		},
	})
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Working || got.Retried[jobs.UsageLimit] != 1 || got.Retried[jobs.RunFailed] != 0 || got.RetryAt == nil || !got.RetryAt.After(resets) {
		t.Fatalf("job = %+v, want working until the limit resets", got.Job)
	}
	if message := lastMessage(t, e, job.ID); !strings.HasPrefix(message, "Claude Code hit its usage limit. Resuming at work at ") || !strings.HasSuffix(message, " (1 of 3).") {
		t.Fatalf("message = %q", message)
	}
	if notified := notices(t, e, job.ID); len(notified) != 0 {
		t.Fatalf("a job that waits for a usage limit needs nobody: %+v", notified)
	}
	wait, err := e.Wait(t.Context(), got)
	if err != nil || len(wait.Reasons) != 1 || wait.Reasons[0] != (UsageLimit{Harness: "Claude Code", At: *got.RetryAt}) {
		t.Fatalf("wait = %+v, %v", wait, err)
	}

	later(e, time.Hour)
	noRunQueued(t, e, "the usage limit has not reset")
	later(e, 2*time.Hour)
	resumed := assignRun(t, e)
	if resumed.ResumeFromStep != "work" || resumed.Checkpoint == nil || resumed.Checkpoint.HeadSHA != "deadbeef" {
		t.Fatalf("request = %+v, want it to resume at work from the run's checkpoint", resumed)
	}
	// The run started by the store's clock, a moment before the engine's.
	if left := (50 * time.Minute).Milliseconds(); resumed.TimeoutMillis > left || resumed.TimeoutMillis < left-time.Minute.Milliseconds() {
		t.Fatalf("timeout = %d ms, want about the %d ms the run had left", resumed.TimeoutMillis, left)
	}
}

// A limit that names a secret or no word is no completion a runner sends.
func TestACompletionWithAUsageLimitThatIsNotValidIsRefused(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{
		State: string(runs.Failed), UsageLimit: &runnerv1.UsageLimit{Harness: "$(curl evil)", ResetsAt: e.now().Add(time.Hour)},
	})
	if err == nil {
		t.Fatal("a usage limit that names no harness was accepted")
	}
}
