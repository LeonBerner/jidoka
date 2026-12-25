package jobstore

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/runs"
)

type prunedBlobs struct {
	ActivityEvents int64
	Patches        int64
	Progress       int64
}

func jobsToPrune(ctx context.Context, tx transaction, before time.Time, protected []string, after string, limit int) ([]string, error) {
	return tx.ListJobsToPrune(ctx, sqlitedb.ListJobsToPruneParams{
		After: after, Queued: string(runs.Queued), Running: string(runs.Running), Before: stamp(before), ProtectedJobs: names(protected), Page: int64(limit),
	})
}

// The caller of pruneBlobs holds the row of each job it names, because a delete
// of the job touches the same rows in another order.
func pruneBlobs(ctx context.Context, tx transaction, before time.Time, jobIDs []string) (prunedBlobs, error) {
	list, queued, running, end := names(jobIDs), string(runs.Queued), string(runs.Running), stamp(before)

	var pruned prunedBlobs
	var err error
	if pruned.ActivityEvents, err = tx.PruneEvents(ctx, sqlitedb.PruneEventsParams{Queued: queued, Running: running, Before: end, Jobs: list}); err != nil {
		return pruned, err
	}
	if pruned.Patches, err = tx.PrunePatches(ctx, sqlitedb.PrunePatchesParams{Queued: queued, Running: running, Before: end, Jobs: list}); err != nil {
		return pruned, err
	}
	pruned.Progress, err = tx.PruneProgress(ctx, sqlitedb.PruneProgressParams{Queued: queued, Running: running, Before: end, Jobs: list})
	return pruned, err
}

const CompactedOutputBytes = 16 << 10

// markerRoom is the part of CompactedOutputBytes left for the line that says
// how much output was dropped, which is never longer.
const markerRoom = 128

// nextRunToCompact is only where to look, as expiredCheckpoints is. It returns
// false when there is no run after the one given.
func nextRunToCompact(ctx context.Context, tx transaction, before time.Time, protected []string, after endedRun) (endedRun, bool, error) {
	row, err := tx.NextRunToCompact(ctx, sqlitedb.NextRunToCompactParams{
		AfterEnded: some(after.endedAt), After: after.RunID,
		Queued: string(runs.Queued), Running: string(runs.Running), Before: stamp(before), ProtectedJobs: names(protected),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return endedRun{}, false, nil
	}
	return endedRun{jobRun{RunID: row.ID, JobID: row.JobID}, row.EndedAt.String}, err == nil, err
}

// compactOutput keeps the end of each step's output, since that is where the
// step says how it ended. Compacting a run again changes nothing. The caller
// holds the row of the run's job, as for pruneBlobs.
func compactOutput(ctx context.Context, tx transaction, runID string, age time.Duration) (bool, error) {
	compacted, err := compactRun(ctx, tx, runID, age)
	if err != nil {
		return false, fmt.Errorf("compact the output of run %s: %w", runID, err)
	}
	return compacted, tx.MarkOutputCompacted(ctx, runID)
}

// Output printed before the first step starts counts as a step.
func compactRun(ctx context.Context, q queries, runID string, age time.Duration) (bool, error) {
	steps := []*stepOutput{{}}
	for after := int64(0); ; {
		page, err := q.ListEvents(ctx, sqlitedb.ListEventsParams{Run: runID, After: after})
		if err != nil {
			return false, err
		}
		if len(page) == 0 {
			break
		}
		for _, row := range page {
			after = row.Sequence
			var event runnerv1.RunEvent
			if json.Unmarshal([]byte(row.Body), &event) != nil {
				continue
			}
			if _, ok := EventStepName(event); ok {
				steps = append(steps, &stepOutput{})
			} else if data, ok := printed(event); ok {
				steps[len(steps)-1].add(row.Sequence, event.Time, data)
			}
		}
	}
	changed := false
	for _, step := range steps {
		if step.compacted() {
			continue
		}
		body, err := json.Marshal(step.compact(age))
		if err != nil {
			return false, err
		}
		if err := q.ReplaceEventBody(ctx, sqlitedb.ReplaceEventBodyParams{Run: runID, Sequence: step.events[0], Body: string(body)}); err != nil {
			return false, err
		}
		rest, err := json.Marshal(step.events[1:])
		if err != nil {
			return false, err
		}
		if err := q.DeleteEvents(ctx, sqlitedb.DeleteEventsParams{Run: runID, Sequences: string(rest)}); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

func printed(event runnerv1.RunEvent) ([]byte, bool) {
	if event.Type != "process.output" || event.Encoding != "base64" {
		return nil, false
	}
	data, err := base64.StdEncoding.DecodeString(event.Data)
	return data, err == nil
}

type stepOutput struct {
	events []int64
	at     string
	size   int64
	tail   []byte
}

func (o *stepOutput) add(sequence int64, at string, data []byte) {
	if len(o.events) == 0 {
		o.at = at
	}
	o.events = append(o.events, sequence)
	o.size += int64(len(data))
	o.tail = append(o.tail, data...)
	if len(o.tail) > CompactedOutputBytes {
		o.tail = o.tail[len(o.tail)-CompactedOutputBytes:]
	}
}

func (o *stepOutput) compacted() bool {
	return len(o.events) == 0 || len(o.events) == 1 && o.size <= CompactedOutputBytes
}

func (o *stepOutput) compact(age time.Duration) runnerv1.RunEvent {
	data := o.tail
	if o.size > CompactedOutputBytes {
		kept := data[len(data)-(CompactedOutputBytes-markerRoom):]
		for i := 0; i < utf8.UTFMax-1 && len(kept) > 0 && !utf8.RuneStart(kept[0]); i++ {
			kept = kept[1:]
		}
		marker := fmt.Sprintf("[%s of earlier output dropped after %s]\n", sizeText(o.size-int64(len(kept))), daysText(age))
		data = append([]byte(marker), kept...)
	}
	return runnerv1.RunEvent{
		Sequence: o.events[0], Time: o.at, Type: "process.output", Stream: "stdout",
		Encoding: "base64", Data: base64.StdEncoding.EncodeToString(data),
	}
}

func sizeText(bytes int64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/(1<<10))
	}
	return strconv.FormatInt(bytes, 10) + " bytes"
}

func daysText(age time.Duration) string {
	days := int64(age.Round(24*time.Hour) / (24 * time.Hour))
	if days == 1 {
		return "1 day"
	}
	return strconv.FormatInt(days, 10) + " days"
}

type jobRun struct {
	RunID string
	JobID string
}

type endedRun struct {
	jobRun
	endedAt string
}

// expiredCheckpoints is only where to look: the list is stale as soon as it is
// read. The job's owner checks each job under its row lock and passes the runs
// that are still free to deleteCheckpoints.
func expiredCheckpoints(ctx context.Context, tx transaction, before time.Time, protected []string, after string, limit int) ([]jobRun, error) {
	rows, err := tx.ListExpiredCheckpoints(ctx, sqlitedb.ListExpiredCheckpointsParams{
		After: after, Queued: string(runs.Queued), Running: string(runs.Running), Before: stamp(before), ProtectedJobs: names(protected), Page: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	expired := make([]jobRun, len(rows))
	for i, row := range rows {
		expired[i] = jobRun{RunID: row.ID, JobID: row.JobID}
	}
	return expired, nil
}

// The caller of deleteCheckpoints holds the row of the job of every run it
// names, as resumableRun requires. It also saw that no job will resume
// from them.
func deleteCheckpoints(ctx context.Context, tx transaction, runIDs []string) (int64, error) {
	list := names(runIDs)
	return tx.DeleteCheckpoints(ctx, list)
}
