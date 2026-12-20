package jobstore

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// heldBytes is how many bytes a job holds in the tables that grow with what its
// runs print and what its gates say. These are its runs' activity events,
// patches, progress and checkpoints, and its log's facts and snapshots. With
// jobID "" it is every job's. The rows of the job itself, its runs, steps and
// entries do not grow with either. They are kept for the job's life, and are
// left out: the newest snapshot, which is counted, holds the job's row.
func heldBytes(t *testing.T, store *Store, jobID string) int64 {
	t.Helper()
	var held int64
	for _, query := range []string{
		`SELECT COALESCE(SUM(OCTET_LENGTH(e.body)), 0) FROM run_activity_events e JOIN runs r ON r.id = e.run WHERE r.job_id = ?`,
		`SELECT COALESCE(SUM(OCTET_LENGTH(p.body)), 0) FROM run_patches p JOIN runs r ON r.id = p.run WHERE r.job_id = ?`,
		`SELECT COALESCE(SUM(OCTET_LENGTH(g.step) + OCTET_LENGTH(g.action) + OCTET_LENGTH(g.partial)), 0) FROM run_progress g JOIN runs r ON r.id = g.run WHERE r.job_id = ?`,
		`SELECT COALESCE(SUM(COALESCE(OCTET_LENGTH(c.patch), 0) + COALESCE(OCTET_LENGTH(c.worktree), 0) + OCTET_LENGTH(c.control_files)), 0) FROM run_checkpoints c JOIN runs r ON r.id = c.run WHERE r.job_id = ?`,
		`SELECT COALESCE(SUM(OCTET_LENGTH(body) + OCTET_LENGTH(job)), 0) FROM job_events WHERE job_id = ?`,
	} {
		args := []any{jobID}
		if jobID == "" {
			query, _, _ = strings.Cut(query, " WHERE ")
			args = nil
		}
		var n int64
		if err := store.q().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		held += n
	}
	return held
}

// busyJob runs a job the way a busy factory does. Its first run prints across
// three steps and stops at a gate whose details are 60 KiB. A person approves,
// and a second run prints as much again across three more steps and ends the
// job done, with a patch. Each step prints perStep bytes on stdout and stderr in
// turn, 4 KiB at a time.
func busyJob(t *testing.T, store *Store, key string, perStep int) Job {
	t.Helper()
	ctx := t.Context()
	job := createJob(t, store, key)
	run := func(steps ...string) string {
		t.Helper()
		if _, err := store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0); err != nil {
			t.Fatal(err)
		}
		claim, err := store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(time.Hour), func(_ runstore.Run, candidate Job) bool {
			return candidate.ID == job.ID
		}, nil)
		if err != nil || claim == nil {
			t.Fatalf("ClaimRun = (%+v, %v)", claim, err)
		}
		var events []json.RawMessage
		add := func(event runnerv1.RunEvent) {
			event.Sequence, event.Time = int64(len(events)+1), database.Stamp(store.now())
			body, _ := json.Marshal(event)
			events = append(events, body)
		}
		for _, step := range steps {
			add(runnerv1.RunEvent{Type: "step.started", Message: "name=" + step})
			add(runnerv1.RunEvent{Type: "process.started", Message: "pid=7"})
			line := fmt.Sprintf("%s: working on %s\n", step, key)
			text := strings.Repeat(line, perStep/len(line)+1)[:perStep]
			for i := 0; len(text) > 0; i++ {
				chunk := text[:min(4<<10, len(text))]
				text = text[len(chunk):]
				add(runnerv1.RunEvent{Type: "process.output", Stream: []string{"stdout", "stderr"}[i%2], Encoding: "base64", Data: base64.StdEncoding.EncodeToString([]byte(chunk))})
			}
			add(runnerv1.RunEvent{Type: "run.completed", Message: "state=succeeded exit_code=0"})
		}
		for len(events) > 0 {
			batch := events[:min(runnerv1.MaxRunEventBatch, len(events))]
			if _, err := store.runs.IngestEvents(ctx, claim.Run.ID, batch); err != nil {
				t.Fatal(err)
			}
			events = events[len(batch):]
		}
		return claim.Run.ID
	}
	gated := run("plan", "spec", "review-spec")
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{
		RunID: gated, Status: runs.Waiting,
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "abc", BaseRef: "origin/main", BaseSHA: "base", Patch: []byte(strings.Repeat("+ a line of the spec\n", 400)), ControlFiles: map[string]string{"spec.md": "# Spec\n"}},
	}, jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: "approve", Message: "Ship the spec?", Details: strings.Repeat("a detail of the spec\n", 60<<10/21)}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApproveGate(ctx, job.ID, "alice", "ship it", "implement", ""); err != nil {
		t.Fatal(err)
	}
	done := run("implement", "test", "review")
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{
		RunID: done, Status: runs.Succeeded, Patch: []byte(strings.Repeat("+ a line of the change\n", 400)),
	}, jobstest.EndedAs(jobs.Done), nil, nil); err != nil {
		t.Fatal(err)
	}
	return job
}

// TestRetentionKeepsTheDatabaseBounded is the measure of done of issue #84: the
// database stays bounded while a factory keeps busy. It runs 60 days of jobs on
// a fake clock, twice the longest window. It applies the default retention at
// the start of each day as the leader does every hour. The retention compacts
// output after 7 days, and empties the rest of the runs' blobs and the
// snapshots after 30.
//
// Three busy jobs run each day. Two print 20 KiB a step, 120 KiB a job, more than
// the 16 KiB a compacted step keeps, and one prints twice as much. Once a job is
// past every window, what it holds must not depend on how much it printed. From
// then on the database must grow by that residual a job and nothing more.
func TestRetentionKeepsTheDatabaseBounded(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	base := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	now := base
	store.SetClock(func() time.Time { return now })

	const days, perDay, perStep = 60, 2, 20 << 10
	type madeJob struct {
		id   string
		day  int
		loud bool
		full int64
	}
	var made []madeJob
	// held is what every job holds at the start of day 30 and of day 60. pages
	// is how many pages of the SQLite file are in use at those times.
	held, pages := map[int]int64{}, map[int]int64{}
	var unbounded int64
	for day := range days {
		for i := range perDay {
			loud := i%2 == 1
			job := busyJob(t, store, fmt.Sprintf("day%02d-job%d", day, i), perStep*(1+i%2))
			full := heldBytes(t, store, job.ID)
			made = append(made, madeJob{id: job.ID, day: day, loud: loud, full: full})
			unbounded += full
		}
		now = base.Add(time.Duration(day+1) * 24 * time.Hour)
		if _, err := store.ApplyRetention(ctx, Retention{}); err != nil {
			t.Fatal(err)
		}
		if next := day + 1; next == 30 || next == 60 {
			held[next] = heldBytes(t, store, "")
			if store.db.Engine() == database.SQLite {
				pages[next] = sqlitePagesInUse(t, store)
			}
		}
	}

	// A job of day d ended at the start of day d, and the last retention ran at
	// the start of day 60. So the jobs of days 0 to 29 are past every window,
	// and those of days 30 to 52 have their output compacted.
	residuals, compacted := map[bool]int64{}, map[bool]int64{}
	fulls := map[bool]int64{}
	for _, job := range made {
		n := heldBytes(t, store, job.id)
		ages := compacted
		if job.day < days-30 {
			ages = residuals
		} else if job.day >= days-7 {
			continue
		}
		if seen, ok := ages[job.loud]; ok && seen != n {
			t.Fatalf("the job of day %d holds %d bytes, another as loud and as old %d", job.day, n, seen)
		}
		ages[job.loud] = n
		fulls[job.loud] = job.full
	}
	t.Logf("a job held %d bytes (%d when twice as loud) when it ended, %d (%d) with its output compacted, and %d (%d) after 30 days",
		fulls[false], fulls[true], compacted[false], compacted[true], residuals[false], residuals[true])
	t.Logf("%d jobs hold %d bytes after %d days, of the %d they would hold without retention, and held %d after 30 days",
		len(made), held[60], days, unbounded, held[30])
	if store.db.Engine() == database.SQLite {
		t.Logf("the SQLite file had %d and %d pages of 4 KiB in use after 30 and 60 days", pages[30], pages[60])
	}

	// What an old job leaves is its log: the facts of its six events and one
	// snapshot of its row. That is under 1% of what it held when it ended. A job
	// that printed twice as much leaves the same.
	residual := residuals[false]
	if residuals[true] != residual || residual*100 > fulls[false] {
		t.Fatalf("an old job holds %d bytes (%d when twice as loud) of the %d it held when it ended", residual, residuals[true], fulls[false])
	}
	// With its output compacted, a job twice as loud holds as much as any other:
	// each step's last 16 KiB. The two differ only by the unfinished line of
	// stdout that a run's progress keeps, which depends on where a chunk cut a line.
	if diff := compacted[true] - compacted[false]; diff*100 > compacted[false] || -diff*100 > compacted[false] {
		t.Fatalf("a job twice as loud holds %d bytes with its output compacted, another %d", compacted[true], compacted[false])
	}
	// At the start of day 30 and of day 60 the windows hold the same jobs' worth
	// of data. So in between, the database grew by the 60 jobs that aged out of
	// them, a residual each. It grew by nothing that grows with what they printed.
	if growth, want := held[60]-held[30], int64(30*perDay)*residual; growth != want {
		t.Fatalf("days 30 to 60 grew the database by %d bytes, want %d: %d jobs of %d", growth, want, 30*perDay, residual)
	}
}

// sqlitePagesInUse is how many pages of the SQLite file hold data. The file
// keeps the pages that retention frees and writes new rows into them.
func sqlitePagesInUse(t *testing.T, store *Store) int64 {
	t.Helper()
	var pages, free int64
	if err := store.q().QueryRowContext(t.Context(), "PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if err := store.q().QueryRowContext(t.Context(), "PRAGMA freelist_count").Scan(&free); err != nil {
		t.Fatal(err)
	}
	return pages - free
}
