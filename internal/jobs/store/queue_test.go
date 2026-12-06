package jobstore

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// runningJobs lists the running runs, and fails the test when it cannot.
func runningJobs(t *testing.T, store *Store) []RunnerJob {
	t.Helper()
	jobs, err := store.RunningJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestRunningJobsAndTheQueue(t *testing.T) {
	store := openStore(t)
	queued := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	now := queued
	store.SetClock(func() time.Time { return now })
	running := createTicket(t, store, "api:1")
	claim := claimRun(t, store, running)
	waiting := createTicket(t, store, "api:2")
	if _, err := store.QueueRun(t.Context(), waiting.ID, "codex", nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	later := createTicket(t, store, "api:3")
	if _, err := store.QueueRun(t.Context(), later.ID, "codex", nil); err != nil {
		t.Fatal(err)
	}

	jobs := runningJobs(t, store)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	job := jobs[0]
	if job.Runner != "runner-1" || job.RunID != claim.Run.ID || job.TicketID != running.ID || job.Title != running.Title || job.Kind != runstore.KindAgent || job.StartedAt.IsZero() {
		t.Fatalf("job = %+v", job)
	}
	queue, err := store.runs.QueueStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if queue.Waiting != 2 || queue.Oldest == nil || !queue.Oldest.Equal(queued) {
		t.Fatalf("queue = %+v", queue)
	}
}

func TestRunningJobsShowWhatAJobIsDoing(t *testing.T) {
	store := openStore(t)
	claim := claimRun(t, store, createTicket(t, store, "api:1"))
	output := func(sequence int, stream, text string) json.RawMessage {
		body, _ := json.Marshal(runnerv1.RunEvent{Sequence: int64(sequence), Type: "process.output", Stream: stream, Encoding: "base64", Data: base64.StdEncoding.EncodeToString([]byte(text))})
		return body
	}
	started := func(sequence int, name, at string) json.RawMessage {
		body, _ := json.Marshal(runnerv1.RunEvent{Sequence: int64(sequence), Type: "step.started", Message: "name=" + name, Time: at})
		return body
	}
	ingest := func(events ...json.RawMessage) RunnerJob {
		t.Helper()
		if _, err := store.runs.IngestEvents(t.Context(), claim.Run.ID, events); err != nil {
			t.Fatal(err)
		}
		return runningJobs(t, store)[0]
	}

	if job := ingest(started(1, "checkout", "2026-11-10T09:00:00Z")); job.Step != "checkout" || job.StepStartedAt == nil || job.Action != "" {
		t.Fatalf("job = %+v", job)
	}
	job := ingest(
		started(2, "work", "2026-11-10T09:01:00Z"),
		output(3, "stdout", "Claude Code started\n▸ Read go.mod\nThinking\n▸ Run go test ./...\n"),
		output(4, "stderr", "▸ not an action on stderr\n"),
		output(5, "stdout", "Plain output\n"),
	)
	if job.Step != "work" || !job.StepStartedAt.Equal(time.Date(2026, 11, 10, 9, 1, 0, 0, time.UTC)) || job.Action != "Run go test ./..." {
		t.Fatalf("job = %+v", job)
	}
	if job := ingest(output(6, "stdout", "▸ Edit src/"), output(7, "stdout", "main.go\n▸ Run go te")); job.Action != "Edit src/main.go" {
		t.Fatalf("an action split across events = %q", job.Action)
	}
	if job := ingest(output(8, "stdout", "st ./...\n")); job.Action != "Run go test ./..." {
		t.Fatalf("an action split across batches = %q", job.Action)
	}
	if job := ingest(started(9, "publish", "2026-11-10T09:05:00Z")); job.Step != "publish" || job.Action != "" {
		t.Fatalf("a new step kept the last one's action: %+v", job)
	}
}

func TestQueuedSpecsCountsWaitingRunsByPreset(t *testing.T) {
	store := openStore(t)
	claimRun(t, store, createTicket(t, store, "api:1"))
	for _, key := range []string{"api:2", "api:3"} {
		if _, err := store.QueueRun(t.Context(), createTicket(t, store, key).ID, "steps", nil); err != nil {
			t.Fatal(err)
		}
	}
	other := request("api:4")
	other.Agent = "review"
	ticket, _, err := store.CreateTicket(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(t.Context(), ticket.ID, "steps", nil); err != nil {
		t.Fatal(err)
	}
	specs, err := store.QueuedSpecs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	presets := map[string]int{}
	for _, spec := range specs {
		presets[spec.Preset] += spec.Waiting
	}
	preset := request("api:5").Agent
	if len(presets) != 2 || presets[preset] != 2 || presets["review"] != 1 {
		t.Fatalf("specs = %+v", specs)
	}
}

func TestRunningOnCountsOnlyTheRunsARunnerHolds(t *testing.T) {
	store := openStore(t)
	count := func(runner string) int {
		t.Helper()
		var running int
		err := store.inTx(t.Context(), func(tx transaction) (err error) {
			running, err = store.runs.RunningOn(t.Context(), tx.Tx, runner)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return running
	}
	if got := count("runner-1"); got != 0 {
		t.Fatalf("running before any claim = %d", got)
	}
	claimRun(t, store, createTicket(t, store, "api:1"))
	if _, err := store.QueueRun(t.Context(), createTicket(t, store, "api:2").ID, "claude", nil); err != nil {
		t.Fatal(err)
	}
	if got := count("runner-1"); got != 1 {
		t.Fatalf("running on the runner that claimed = %d, want 1 (a queued run does not count)", got)
	}
	if got := count("runner-2"); got != 0 {
		t.Fatalf("running on another runner = %d", got)
	}
}
