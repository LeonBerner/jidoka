package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// startSteps starts a system whose ship pipeline clones, builds, runs the test
// command given, and checks what the test left in the workspace.
func startSteps(t *testing.T, test string) (*system, jobstore.Job) {
	t.Helper()
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		pipeline := fmt.Sprintf(`description: Test.
steps:
  - name: checkout
    run: gh repo clone "$JIDOKA_REPO" . -- --quiet
  - name: build
    run: echo built > built.txt
  - name: test
    run: %q
  - name: check
    run: cat tested.txt > "$JIDOKA_DIR/result.md"
`, test)
		writeFile(t, filepath.Join(directory, "pipelines/ship.yaml"), pipeline, 0o600)
	}})
	job, created, err := s.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "Add a thing", Body: "THE REQUEST", Agent: "ship", CreatedBy: "alice", SourceKey: "api:1"})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return s, job
}

func TestStepsRunInOrderInOneWorkspace(t *testing.T) {
	s, job := startSteps(t, "test -f built.txt && echo tested > tested.txt")
	s.waitForState(t, job.ID, jobs.Done)

	history, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	run := history[0]
	if run.Status != runs.Succeeded || run.Report.Summary != "tested" {
		t.Fatalf("run = %+v", run)
	}
	if got := stepStates(run); got != "checkout=succeeded build=succeeded test=succeeded check=succeeded" {
		t.Fatalf("steps = %s", got)
	}
	if run.Stages[0].Kind != "step" {
		t.Fatalf("steps = %+v", run.Stages)
	}
}

// The local runner reaches the control plane over one stream, which Serve
// holds open over HTTP/2 in the clear. Docker and Kubernetes runners use the
// same daemon.
func TestTheLocalRunnerTalksToTheControlPlaneOverAStream(t *testing.T) {
	s, job := startSteps(t, "echo tested > tested.txt")
	s.waitForState(t, job.ID, jobs.Done)
	log := s.runnerLog.String()
	if !strings.Contains(log, "jidoka: connected to the control plane at http://"+s.address+" over a stream\n") || strings.Contains(log, "long poll") {
		t.Fatalf("runner log:\n%s", log)
	}
}

func TestAFailedStepEndsTheRun(t *testing.T) {
	s, job := startSteps(t, "echo the tests failed >&2; exit 3")
	s.waitForState(t, job.ID, jobs.Failed)

	history, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	run := history[0]
	if run.Status != runs.Failed || run.Report != nil || run.Stages[2].Error == "" {
		t.Fatalf("run = %+v", run)
	}
	entries, err := s.store.Entries(t.Context(), job.ID)
	if err != nil || !strings.Contains(entries[len(entries)-1].Body, "step test: ") {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	if got := stepStates(run); got != "checkout=succeeded build=succeeded test=failed check="+runnerv1.StageSkipped {
		t.Fatalf("steps = %s", got)
	}
}
