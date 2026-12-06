package runstore_test

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestOnOutputNamesTheRunOnlyWhenIngestStoredANewEvent(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	ctx := t.Context()
	var seen []string
	f.store.OnOutput(func(job, run string) { seen = append(seen, job+"/"+run) })

	if _, err := f.store.IngestEvents(ctx, runID, []json.RawMessage{event(1, "step.started", "name=a")}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"job-1/" + runID}; fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Fatalf("after a new event: %v, want %v", seen, want)
	}

	seen = nil
	if _, err := f.store.IngestEvents(ctx, runID, []json.RawMessage{event(1, "step.started", "name=a")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.IngestEvents(ctx, runID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.IngestEvents(ctx, runID, []json.RawMessage{event(3, "step.started", "name=gap")}); err == nil {
		t.Fatal("an event after a gap was stored")
	}
	if len(seen) != 0 {
		t.Fatalf("OnOutput was called with nothing new stored, or on a rollback: %v", seen)
	}
}
