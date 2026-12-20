package runstore

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

type Aged struct {
	Age           time.Duration
	ProtectedJobs []string
}

type Pruned struct {
	ActivityEvents int64
	Patches        int64
	Progress       int64
}

// No run resumes from the blobs that PruneBlobs deletes, so the caller need not
// hold the jobs' rows.
func (s *Store) PruneBlobs(ctx context.Context, tx *sql.Tx, aged Aged) (Pruned, error) {
	protected, err := names(aged.ProtectedJobs)
	if err != nil {
		return Pruned{}, err
	}
	queries := s.bind(tx)
	queued, running := string(runs.Queued), string(runs.Running)
	before := stamp(s.now().Add(-aged.Age))

	var pruned Pruned
	if pruned.ActivityEvents, err = queries.PruneEvents(ctx, sqlitedb.PruneEventsParams{Queued: queued, Running: running, Before: before, ProtectedJobs: protected}); err != nil {
		return pruned, err
	}
	if pruned.Patches, err = queries.PrunePatches(ctx, sqlitedb.PrunePatchesParams{Queued: queued, Running: running, Before: before, ProtectedJobs: protected}); err != nil {
		return pruned, err
	}
	pruned.Progress, err = queries.PruneProgress(ctx, sqlitedb.PruneProgressParams{Queued: queued, Running: running, Before: before, ProtectedJobs: protected})
	return pruned, err
}

const CompactedOutputBytes = 16 << 10

// markerRoom is the part of CompactedOutputBytes left for the line that says
// how much output was dropped, which is never longer.
const markerRoom = 128

// CompactOutput keeps the end of each step's output, since that is where the
// step says how it ended. Compacting a run again changes nothing. The caller
// calls again while took equals limit.
func (s *Store) CompactOutput(ctx context.Context, tx *sql.Tx, aged Aged, limit int) (took int, changed int64, err error) {
	protected, err := names(aged.ProtectedJobs)
	if err != nil {
		return 0, 0, err
	}
	queries := s.bind(tx)
	ids, err := queries.ListRunsToCompact(ctx, sqlitedb.ListRunsToCompactParams{
		Queued: string(runs.Queued), Running: string(runs.Running), Before: stamp(s.now().Add(-aged.Age)),
		ProtectedJobs: protected, PageLimit: int64(limit),
	})
	if err != nil {
		return 0, 0, err
	}
	for _, id := range ids {
		compacted, err := compactRun(ctx, queries, id, aged.Age)
		if err != nil {
			return 0, 0, fmt.Errorf("compact the output of run %s: %w", id, err)
		}
		if compacted {
			changed++
		}
		if err := queries.MarkOutputCompacted(ctx, id); err != nil {
			return 0, 0, err
		}
	}
	return len(ids), changed, nil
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

type ExpiredCheckpoint struct {
	RunID string
	JobID string
}

// ExpiredCheckpoints is only where to look: the list is stale as soon as it is
// read. The job's owner checks each job under its row lock and passes the runs
// that are still free to DeleteCheckpoints.
func (s *Store) ExpiredCheckpoints(ctx context.Context, tx *sql.Tx, age time.Duration) ([]ExpiredCheckpoint, error) {
	rows, err := s.bind(tx).ListExpiredCheckpoints(ctx, sqlitedb.ListExpiredCheckpointsParams{Queued: string(runs.Queued), Running: string(runs.Running), Before: stamp(s.now().Add(-age))})
	if err != nil {
		return nil, err
	}
	expired := make([]ExpiredCheckpoint, len(rows))
	for i, row := range rows {
		expired[i] = ExpiredCheckpoint{RunID: row.ID, JobID: row.JobID}
	}
	return expired, nil
}

// The caller of DeleteCheckpoints holds the row of the job of every run it
// names, as LatestCheckpointTx requires. It also saw that no job will resume
// from them.
func (s *Store) DeleteCheckpoints(ctx context.Context, tx *sql.Tx, runIDs []string) (int64, error) {
	list, err := names(runIDs)
	if err != nil {
		return 0, err
	}
	return s.bind(tx).DeleteCheckpoints(ctx, list)
}
