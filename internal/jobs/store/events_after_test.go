package jobstore

import "testing"

func TestEventsAfterPagesTheLogFromASeqAndLastEventSeqNamesTheNewest(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	job := createJob(t, store, "api:after")
	claim := claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, "done")
	all, err := store.Events(ctx, job.ID)
	if err != nil || len(all) < 2 {
		t.Fatalf("events = %v, err = %v", all, err)
	}
	last := all[len(all)-1].Seq

	if got, err := store.LastEventSeq(ctx, job.ID); err != nil || got != last {
		t.Fatalf("LastEventSeq = %d, err = %v, want %d", got, err, last)
	}
	if got, err := store.LastEventSeq(ctx, "j_missing"); err != nil || got != 0 {
		t.Fatalf("LastEventSeq of a missing job = %d, err = %v, want 0", got, err)
	}
	if got, err := store.EventsAfter(ctx, job.ID, 0, 1); err != nil || len(got) != 1 || got[0].Seq != 1 {
		t.Fatalf("first page = %v, err = %v", got, err)
	}
	if got, err := store.EventsAfter(ctx, job.ID, 1, 100); err != nil || len(got) != len(all)-1 || got[0].Seq != 2 || got[len(got)-1].Seq != last {
		t.Fatalf("after 1 = %v, err = %v", got, err)
	}
	if got, err := store.EventsAfter(ctx, job.ID, last, 100); err != nil || len(got) != 0 {
		t.Fatalf("after the last = %v, err = %v", got, err)
	}
}
