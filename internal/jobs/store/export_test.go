package jobstore

import (
	"bytes"
	"errors"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

func TestExportEventsWritesTheWholeLogOfAJob(t *testing.T) {
	ctx := t.Context()
	store := openStore(t)
	for _, id := range everyEvent(t, store) {
		records, err := store.Events(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		last, err := store.LastEventSeq(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		exported, err := store.ExportEvents(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(exported) != len(records) || int64(len(exported)) != last {
			t.Fatalf("job %s exports %d events, want the %d of its log, whose last seq is %d", id, len(exported), len(records), last)
		}
		for i, event := range exported {
			record := records[i]
			if event.JobID != id || event.Seq != int64(i+1) || event.Type != string(record.Type) || event.Version != record.Version ||
				event.Actor != record.Actor || event.At != database.Stamp(record.At) || !bytes.Equal(event.Body, record.Body) {
				t.Errorf("job %s exports event %d as %+v, want %+v", id, i+1, event, record)
			}
		}
	}
}

func TestExportEventsOfAJobWithNoEventsIsNotFound(t *testing.T) {
	if _, err := openStore(t).ExportEvents(t.Context(), "j_missing"); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("ExportEvents = %v, want ErrNotFound", err)
	}
}
