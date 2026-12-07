package jobstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// A job's event log can leave the database and come back. An export reads it as it is
// stored, for an audit, and an import writes it into a database that does not have the job,
// then writes the job's row and touches from it the way a rebuild does (projection.go). The
// job's entries, runs and outbox rows stay behind, so an import sends nothing.

// ExportedEvent is one event of a job's log as an export writes it. Body and Job are the JSON
// the store holds, so a log that is exported, imported and exported again is the same bytes.
type ExportedEvent struct {
	JobID   string `json:"job_id"`
	Seq     int64  `json:"seq"`
	Type    string `json:"type"`
	Version int    `json:"version"`
	Actor   string `json:"actor"`
	// At is the event's time as the store stamped it.
	At   string          `json:"at"`
	Body json.RawMessage `json:"body"`
	// Job is the snapshot of the job the event left. It is absent when the event has none.
	Job json.RawMessage `json:"job,omitempty"`
}

// ExportEvents reads a job's whole event log, oldest first. It is ErrNotFound for a job that
// has no events.
func (s *Store) ExportEvents(ctx context.Context, jobID string) ([]ExportedEvent, error) {
	rows, err := s.pool.ListJobEvents(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	exported := make([]ExportedEvent, len(rows))
	for i, row := range rows {
		exported[i] = ExportedEvent{
			JobID: row.JobID, Seq: row.Seq, Type: row.Type, Version: int(row.Version), Actor: row.Actor, At: row.At,
			Body: json.RawMessage(row.Body),
		}
		if row.Job != "" {
			exported[i].Job = json.RawMessage(row.Job)
		}
	}
	return exported, nil
}

// Imported is what ImportEvents did.
type Imported struct {
	// New is how many jobs it wrote: their logs, and the row and touches each log projects.
	New int
	// Unchanged is how many already had exactly the log it was given.
	Unchanged int
}

// ImportEvents writes the logs of jobs this database does not have. The events of each job
// must be its whole log in order, seq 1 to n, and its last event must carry a snapshot of the
// job, which becomes the job's row and touches. It checks every log before it writes one. A
// job that already has exactly its log is unchanged, so a second import changes nothing, and
// a job that has a row or other events is an error naming the job. Each job is written in its
// own transaction that holds its row, as every append does, so the jobs before an error stay
// written.
func (s *Store) ImportEvents(ctx context.Context, events []ExportedEvent) (Imported, error) {
	logs, err := importedLogs(events)
	if err != nil {
		return Imported{}, err
	}
	var imported Imported
	for _, log := range logs {
		written, err := s.importLog(ctx, log)
		if err != nil {
			return imported, err
		}
		if written {
			imported.New++
		} else {
			imported.Unchanged++
		}
	}
	return imported, nil
}

// importLog writes a job's log and the projection it reads back from it, unless the job has
// exactly that log already.
func (s *Store) importLog(ctx context.Context, log []sqlitedb.JobEvent) (written bool, err error) {
	id := log[0].JobID
	err = s.inTx(ctx, func(tx transaction) error {
		_, err := loadJobForUpdate(ctx, tx, id)
		hasRow := err == nil
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		have, err := tx.ListJobEvents(ctx, id)
		if err != nil {
			return err
		}
		if slices.Equal(have, log) {
			return nil
		}
		if hasRow || len(have) > 0 {
			return fmt.Errorf("job %s is in this database with a different log, so it was not imported", id)
		}
		for _, event := range log {
			if err := tx.ImportJobEvent(ctx, sqlitedb.ImportJobEventParams(event)); err != nil {
				return err
			}
		}
		if _, err := writeProjection(ctx, tx, id); err != nil {
			return err
		}
		tx.changed(id, "")
		written = true
		return nil
	})
	return written, err
}

// importedLogs groups events into one log per job, in the order the jobs first appear, as the
// rows the store would hold, and checks that each is a whole log.
func importedLogs(events []ExportedEvent) ([][]sqlitedb.JobEvent, error) {
	var logs [][]sqlitedb.JobEvent
	index := map[string]int{}
	for _, event := range events {
		row, err := event.row()
		if err != nil {
			return nil, err
		}
		i, ok := index[row.JobID]
		if !ok {
			i = len(logs)
			index[row.JobID] = i
			logs = append(logs, nil)
		}
		logs[i] = append(logs[i], row)
	}
	for _, log := range logs {
		if err := checkLog(log); err != nil {
			return nil, err
		}
	}
	return logs, nil
}

// row is the event as the store holds it, with its JSON written as an export writes it.
func (e ExportedEvent) row() (sqlitedb.JobEvent, error) {
	if e.JobID == "" {
		return sqlitedb.JobEvent{}, fmt.Errorf("event %d names no job", e.Seq)
	}
	where := fmt.Sprintf("job %s event %d", e.JobID, e.Seq)
	if at, err := time.Parse(time.RFC3339Nano, e.At); err != nil || database.Stamp(at) != e.At {
		return sqlitedb.JobEvent{}, fmt.Errorf("%s: at %q is not a time as the store stamps it", where, e.At)
	}
	if len(e.Body) == 0 {
		return sqlitedb.JobEvent{}, fmt.Errorf("%s has no body", where)
	}
	// Marshalling checks the JSON and writes it as an export does.
	body, err := json.Marshal(e.Body)
	if err != nil {
		return sqlitedb.JobEvent{}, fmt.Errorf("%s: its body is not JSON: %w", where, err)
	}
	row := sqlitedb.JobEvent{
		JobID: e.JobID, Seq: e.Seq, Type: e.Type, Version: int64(e.Version), Body: string(body), Actor: e.Actor, At: e.At,
	}
	if len(e.Job) > 0 {
		snap, err := json.Marshal(e.Job)
		if err != nil {
			return sqlitedb.JobEvent{}, fmt.Errorf("%s: its snapshot is not JSON: %w", where, err)
		}
		row.Job = string(snap)
	}
	return row, nil
}

// checkLog fails unless log is a job's whole log: seq 1 to n in order, every snapshot one of
// this job that the store can read, and one on the last event, which the job projects to.
func checkLog(log []sqlitedb.JobEvent) error {
	id := log[0].JobID
	for i, event := range log {
		if event.Seq != int64(i+1) {
			return fmt.Errorf("job %s: its event %d has seq %d, but a log runs 1, 2, 3 with no gap", id, i+1, event.Seq)
		}
		if event.Job == "" {
			continue
		}
		snap, err := decodeSnapshot(event.Job)
		if err != nil {
			return fmt.Errorf("job %s event %d: %w", id, event.Seq, err)
		}
		if snap.Job.ID != id {
			return fmt.Errorf("job %s event %d: its snapshot is of job %q", id, event.Seq, snap.Job.ID)
		}
	}
	if log[len(log)-1].Job == "" {
		return fmt.Errorf("job %s: its last event has no snapshot, so nothing says what the job is", id)
	}
	return nil
}
