package jobstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// exportAll exports the logs of jobs, one after another, and their JSON lines.
func exportAll(t *testing.T, store *Store, ids []string) ([]ExportedEvent, string) {
	t.Helper()
	var all []ExportedEvent
	var lines bytes.Buffer
	encoder := json.NewEncoder(&lines)
	for _, id := range ids {
		events, err := store.ExportEvents(t.Context(), id)
		if err != nil {
			t.Fatalf("ExportEvents(%s): %v", id, err)
		}
		for _, event := range events {
			if err := encoder.Encode(event); err != nil {
				t.Fatal(err)
			}
		}
		all = append(all, events...)
	}
	return all, lines.String()
}

// readLines reads events back from the JSON lines of an export.
func readLines(t *testing.T, lines string) []ExportedEvent {
	t.Helper()
	var events []ExportedEvent
	decoder := json.NewDecoder(strings.NewReader(lines))
	for decoder.More() {
		var event ExportedEvent
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	return events
}

// sameJob fails unless the job reads back alike from both stores: its row, its touches and
// its events.
func sameJob(t *testing.T, want, got *Store, id string) {
	t.Helper()
	ctx := t.Context()
	wantJob, err := want.Job(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	gotJob, err := got.Job(ctx, id)
	if err != nil {
		t.Fatalf("job %s: %v", id, err)
	}
	if !reflect.DeepEqual(gotJob, wantJob) {
		t.Errorf("job %s reads back\n  as:   %+v\n  want: %+v", id, gotJob, wantJob)
	}
	wantTouches, _ := want.pool.ListJobTouches(ctx, id)
	gotTouches, err := got.pool.ListJobTouches(ctx, id)
	if err != nil || !reflect.DeepEqual(gotTouches, wantTouches) {
		t.Errorf("touches of %s = %+v, %v, want %+v", id, gotTouches, err, wantTouches)
	}
	wantEvents, _ := want.Events(ctx, id)
	gotEvents, err := got.Events(ctx, id)
	if err != nil || !reflect.DeepEqual(gotEvents, wantEvents) {
		t.Errorf("events of %s = %+v, %v, want %+v", id, gotEvents, err, wantEvents)
	}
}

func TestAnExportedLogImportsIntoAnotherDatabaseAsTheSameJob(t *testing.T) {
	ctx := t.Context()
	source := openStore(t)
	ids, touched := everyEvent(t, source)
	// An event may have no snapshot. Only the last one must have one.
	if _, err := source.q().ExecContext(ctx, `UPDATE job_events SET job='' WHERE job_id=? AND seq=1`, touched); err != nil {
		t.Fatal(err)
	}
	events, lines := exportAll(t, source, ids)
	for _, event := range events {
		if event.JobID == touched && event.Seq == 1 && event.Job != nil {
			t.Fatalf("event 1 of %s exports a snapshot it does not have: %s", touched, event.Job)
		}
	}

	target := openStore(t)
	seen := changes(target)
	imported, err := target.ImportEvents(ctx, readLines(t, lines))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Imported{New: len(ids)}); imported != want {
		t.Fatalf("ImportEvents = %+v, want %+v", imported, want)
	}
	var want []string
	for _, id := range ids {
		sameJob(t, source, target, id)
		want = append(want, id+"/")
	}
	if fmt.Sprint(*seen) != fmt.Sprint(want) {
		t.Errorf("OnChange saw %v, want each job once: %v", *seen, want)
	}
	if _, again := exportAll(t, target, ids); again != lines {
		t.Errorf("the imported logs export as\n%s\nwant\n%s", again, lines)
	}

	*seen = nil
	imported, err = target.ImportEvents(ctx, readLines(t, lines))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Imported{Unchanged: len(ids)}); imported != want || len(*seen) != 0 {
		t.Fatalf("a second ImportEvents = %+v and OnChange saw %v, want %+v and nothing", imported, *seen, want)
	}
}

func TestExportEventsOfAJobWithNoEventsIsNotFound(t *testing.T) {
	if _, err := openStore(t).ExportEvents(t.Context(), "j_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ExportEvents = %v, want ErrNotFound", err)
	}
}

func TestImportEventsRefusesAJobTheDatabaseHasAndChangesNothing(t *testing.T) {
	ctx := t.Context()
	source := openStore(t)
	job := createJob(t, source, "api:conflict")
	claimRun(t, source, job)
	events, lines := exportAll(t, source, []string{job.ID})

	target := openStore(t)
	if _, err := target.ImportEvents(ctx, events); err != nil {
		t.Fatal(err)
	}
	// The job moves on in the target, so its log there is no longer the export.
	if _, err := target.Cancel(ctx, job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	_, before := exportAll(t, target, []string{job.ID})
	cancelled := reload(t, target, job.ID)
	if _, err := target.ImportEvents(ctx, readLines(t, lines)); err == nil || !strings.Contains(err.Error(), job.ID) {
		t.Fatalf("import over a job with a longer log = %v, want an error naming %s", err, job.ID)
	}
	if _, after := exportAll(t, target, []string{job.ID}); after != before {
		t.Fatalf("a refused import changed the log\n%s\nwant\n%s", after, before)
	}
	if got := reload(t, target, job.ID); !reflect.DeepEqual(got, cancelled) {
		t.Fatalf("a refused import changed the job to %+v", got)
	}

	// A job that has a row and no events is refused too.
	if _, err := target.q().ExecContext(ctx, `DELETE FROM job_events WHERE job_id=?`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := target.ImportEvents(ctx, readLines(t, lines)); err == nil || !strings.Contains(err.Error(), job.ID) {
		t.Fatalf("import over a job with a row = %v, want an error naming %s", err, job.ID)
	}
	if _, err := target.ExportEvents(ctx, job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a refused import wrote events: %v", err)
	}
}

func TestImportEventsRefusesALogItCannotProjectAndWritesNoJob(t *testing.T) {
	source := openStore(t)
	good := createJob(t, source, "api:good")
	bad := createJob(t, source, "api:bad")
	claimRun(t, source, bad)
	if _, err := source.Cancel(t.Context(), bad.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	other, _ := exportAll(t, source, []string{good.ID})

	for name, spoil := range map[string]func([]ExportedEvent) []ExportedEvent{
		"a gap in seq":   func(log []ExportedEvent) []ExportedEvent { return append(log[:1], log[2:]...) },
		"an event twice": func(log []ExportedEvent) []ExportedEvent { return append(log, log[len(log)-1]) },
		"no snapshot on the last event": func(log []ExportedEvent) []ExportedEvent {
			log[len(log)-1].Job = nil
			return log
		},
		"a snapshot of another job": func(log []ExportedEvent) []ExportedEvent {
			log[len(log)-1].Job = other[0].Job
			return log
		},
		"a snapshot the store cannot read": func(log []ExportedEvent) []ExportedEvent {
			log[len(log)-1].Job = json.RawMessage(`{"job":{"OldColumn":"x"},"touches":[]}`)
			return log
		},
		"a body that is not JSON": func(log []ExportedEvent) []ExportedEvent {
			log[1].Body = json.RawMessage(`{"run":`)
			return log
		},
		"a time the store does not stamp": func(log []ExportedEvent) []ExportedEvent {
			log[1].At = "2026-11-28 10:00"
			return log
		},
	} {
		t.Run(name, func(t *testing.T) {
			events, _ := exportAll(t, source, []string{good.ID, bad.ID})
			target := openStore(t)
			_, err := target.ImportEvents(t.Context(), append(events[:1:1], spoil(events[1:])...))
			if err == nil || !strings.Contains(err.Error(), bad.ID) {
				t.Fatalf("ImportEvents = %v, want an error naming %s", err, bad.ID)
			}
			// Every log is checked before any is written, so the good job is not written either.
			for _, id := range []string{good.ID, bad.ID} {
				if _, err := target.Job(t.Context(), id); !errors.Is(err, ErrNotFound) {
					t.Errorf("job %s after a refused import: %v, want ErrNotFound", id, err)
				}
			}
		})
	}
}
