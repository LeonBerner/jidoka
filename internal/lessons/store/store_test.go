package lessonstore

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/lessons"
)

var now = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

func openStore(t *testing.T) *Store {
	t.Helper()
	store := New(databasetest.Open(t))
	store.SetClock(func() time.Time { return now })
	return store
}

func correction(job int) lessons.Evidence {
	return lessons.Evidence{
		ID: fmt.Sprintf("ev_%d", job), JobID: fmt.Sprintf("j_%d", job), Repo: "owner/app", PRURL: fmt.Sprintf("https://github.com/owner/app/pull/%d", job),
		URL: fmt.Sprintf("https://github.com/owner/app/pull/%d#discussion_r1", job), Author: "alice", Kind: lessons.Comment,
		At: now.Add(-time.Duration(job) * time.Hour), Quote: "Wrap the error.",
	}
}

func keep(t *testing.T, store *Store, job int) {
	t.Helper()
	read := Read{JobID: fmt.Sprintf("j_%d", job), MergedAt: now.Add(-time.Duration(job) * time.Minute)}
	if err := store.Keep(t.Context(), read, []lessons.Evidence{correction(job)}); err != nil {
		t.Fatal(err)
	}
}

// pass reads the store's input and plans with one group that puts every piece
// of evidence in one lesson. Then it applies the plan, as a lessons pass would.
func pass(t *testing.T, store *Store, job string) lessons.PassPlan {
	t.Helper()
	free, held, err := store.Input(t.Context(), now.Add(-lessons.Defaults.Quiet()))
	if err != nil {
		t.Fatal(err)
	}
	group := lessons.Group{Statement: "Wrap errors with context.", Change: lessons.Rule}
	for _, lesson := range held {
		group.Lesson = lesson.ID
	}
	for _, each := range free {
		group.Evidence = append(group.Evidence, each.ID)
	}
	plan := lessons.Plan(lessons.Input{Config: lessons.Defaults, MergedJobs: 100, Evidence: free, Lessons: held}, []lessons.Group{group}, job, now)
	if err := store.Apply(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestAJobIsReadOnceUntilItMergesAgain(t *testing.T) {
	store := openStore(t)
	first := Read{JobID: "j_1", MergedAt: now.Add(-time.Hour)}
	second := Read{JobID: "j_2", MergedAt: now.Add(-30 * time.Minute)}
	if err := store.Keep(t.Context(), first, []lessons.Evidence{correction(1)}); err != nil {
		t.Fatal(err)
	}
	again := Read{JobID: "j_1", MergedAt: now.Add(-time.Minute)}
	unread, err := store.Unread(t.Context(), []Read{first, second, again})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(unread, []Read{second, again}) {
		t.Fatalf("unread = %+v", unread)
	}
}

func TestEvidenceReadTwiceCountsOnceAndStaysInItsLesson(t *testing.T) {
	store := openStore(t)
	keep(t, store, 1)
	keep(t, store, 1)
	keep(t, store, 2)
	pass(t, store, "j_pass1")
	keep(t, store, 2)
	free, held, err := store.Input(t.Context(), now.Add(-lessons.Defaults.Quiet()))
	if err != nil {
		t.Fatal(err)
	}
	if len(free) != 0 || len(held) != 1 || len(held[0].Evidence) != 2 || held[0].Evidence[0] != correction(2) {
		t.Fatalf("free = %+v, held = %+v", free, held)
	}
}

func TestThreeJobsAcrossTwoPassesLeaveOneProposedLesson(t *testing.T) {
	store := openStore(t)
	keep(t, store, 1)
	keep(t, store, 2)
	if plan := pass(t, store, "j_pass1"); len(plan.Proposed) != 0 {
		t.Fatalf("two jobs proposed %q", plan.Proposed)
	}
	keep(t, store, 3)
	plan := pass(t, store, "j_pass2")
	proposed, err := store.Lessons(t.Context(), lessons.Proposed)
	if err != nil {
		t.Fatal(err)
	}
	if len(proposed) != 1 || !slices.Equal(plan.Proposed, []string{proposed[0].ID}) {
		t.Fatalf("proposed = %+v, plan proposed %q", proposed, plan.Proposed)
	}
	got := proposed[0]
	if got.ProposedIn != "j_pass2" || got.ProposedJobs != 3 || got.Scope != "owner/app" || len(got.Evidence) != 3 || !got.LastEvidenceAt.Equal(correction(1).At) {
		t.Fatalf("proposed lesson = %+v", got)
	}
	if _, held, _ := store.Input(t.Context(), now.Add(-lessons.Defaults.Quiet())); len(held) != 0 {
		t.Fatalf("the next pass reads the proposed lesson again: %+v", held)
	}
}

func TestSettleMovesALessonOnlyFromTheStateItWasReadIn(t *testing.T) {
	store := openStore(t)
	keep(t, store, 1)
	keep(t, store, 2)
	keep(t, store, 3)
	id := pass(t, store, "j_pass").Proposed[0]
	if err := store.Settle(t.Context(), id, lessons.Candidate, lessons.Expired); err != nil {
		t.Fatal(err)
	}
	if err := store.Settle(t.Context(), id, lessons.Proposed, lessons.Rejected); err != nil {
		t.Fatal(err)
	}
	rejected, err := store.Lessons(t.Context(), lessons.Rejected)
	if err != nil {
		t.Fatal(err)
	}
	if len(rejected) != 1 || rejected[0].ID != id || rejected[0].ProposedJobs != 3 {
		t.Fatalf("rejected = %+v", rejected)
	}
}
