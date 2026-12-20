package jobstore

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// claimedJobs claims up to most runs at once and returns their jobs in the
// order they were claimed.
func claimedJobs(t *testing.T, store *Store, caps ProjectCaps, most int) []string {
	t.Helper()
	claims, err := store.ClaimRuns(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, caps, most)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(claims))
	for i, claim := range claims {
		if claim.Job.State != jobs.Working || claim.Run.Runner != "runner-1" {
			t.Fatalf("claim %d = job %s %s, run of %q, want a working job and a run of runner-1", i, claim.Job.ID, claim.Job.State, claim.Run.Runner)
		}
		ids[i] = claim.Job.ID
	}
	return ids
}

func TestARunnerClaimsSeveralRunsAtOnceOldestFirst(t *testing.T) {
	store := openStore(t)
	var queued []string
	for i := range 5 {
		queued = append(queued, queuedJob(t, store, fmt.Sprintf("api:%d", i), "owner/repo").ID)
	}
	if got := claimedJobs(t, store, nil, 3); fmt.Sprint(got) != fmt.Sprint(queued[:3]) {
		t.Fatalf("claimed %v, want the three oldest %v", got, queued[:3])
	}
	if got := claimedJobs(t, store, nil, 3); fmt.Sprint(got) != fmt.Sprint(queued[3:]) {
		t.Fatalf("claimed %v, want the two left %v", got, queued[3:])
	}
	if got := claimedJobs(t, store, nil, 3); len(got) != 0 {
		t.Fatalf("claimed %v from an empty queue", got)
	}
}

func TestClaimingSeveralRunsAtOnceKeepsAProjectsCap(t *testing.T) {
	store := openStore(t)
	capped := []string{queuedJob(t, store, "api:1", "owner/repo").ID, queuedJob(t, store, "api:2", "owner/repo").ID}
	queuedJob(t, store, "api:3", "owner/repo")
	other := queuedJob(t, store, "api:4", "owner/other").ID
	want := append(append([]string(nil), capped...), other)
	if got := claimedJobs(t, store, ProjectCaps{"owner/repo": 2}, 5); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("claimed %v, want %v: two of the project capped at two, and the other project's", got, want)
	}
}

// A claim counts the places of one project at most, so it never waits for two
// locks. The runs of another capped project wait for the next claim.
func TestAClaimTakesThePlacesOfOneProjectAtMost(t *testing.T) {
	store := openStore(t)
	first := queuedJob(t, store, "api:1", "owner/one").ID
	second := queuedJob(t, store, "api:2", "owner/two").ID
	third := queuedJob(t, store, "api:3", "owner/one").ID
	free := queuedJob(t, store, "api:4", "owner/free").ID
	caps := ProjectCaps{"owner/one": 5, "owner/two": 5}
	if got, want := claimedJobs(t, store, caps, 4), []string{first, third, free}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("claimed %v, want %v", got, want)
	}
	if got := claimedJobs(t, store, caps, 4); fmt.Sprint(got) != fmt.Sprint([]string{second}) {
		t.Fatalf("claimed %v, want %s of the other capped project", got, second)
	}
}

// On PostgreSQL the claims run at once; SQLite runs one at a time.
func TestBatchClaimsAtOnceTakeEachRunOnceAndKeepTheCap(t *testing.T) {
	store := openStore(t)
	const queued, limit = 30, 7
	for i := range queued {
		repo := "owner/free"
		if i%2 == 0 {
			repo = "owner/repo"
		}
		queuedJob(t, store, fmt.Sprintf("api:%d", i), repo)
	}
	caps := ProjectCaps{"owner/repo": limit}
	var mu sync.Mutex
	seen := map[string]bool{}
	capped := 0
	var wait sync.WaitGroup
	for runner := range 6 {
		wait.Go(func() {
			for {
				claims, err := store.ClaimRuns(t.Context(), fmt.Sprintf("runner-%d", runner), []string{"claude"}, time.Now().Add(time.Minute), nil, caps, 4)
				if err != nil {
					t.Error(err)
					return
				}
				if len(claims) == 0 {
					return
				}
				mu.Lock()
				for _, claim := range claims {
					if seen[claim.Run.ID] {
						t.Errorf("run %s was claimed twice", claim.Run.ID)
					}
					seen[claim.Run.ID] = true
					if claim.Job.Repo == "owner/repo" {
						capped++
					}
				}
				mu.Unlock()
			}
		})
	}
	wait.Wait()
	if want := queued/2 + limit; len(seen) != want || capped != limit {
		t.Fatalf("claimed %d runs, %d of the capped project; want %d, %d", len(seen), capped, want, limit)
	}
}
