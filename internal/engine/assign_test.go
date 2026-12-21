package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestARunnerIsGivenSeveralRunsAtOnceOldestFirst(t *testing.T) {
	e := newEngine(t)
	var want []string
	for i := range 6 {
		want = append(want, newJob(t, e, jobstore.NewJob{SourceKey: fmt.Sprintf("key:%d", i)}).ID)
	}
	queueRuns(t, e)
	hello := runnerv1.Hello{Harnesses: []string{"steps"}}
	assign := func() []string {
		var got []string
		given, err := e.AssignMany(t.Context(), "runner-1", hello, 4, func(request *runnerv1.RunRequest) {
			if request.Pipeline != "default" || !runnerv1.ValidRunID(request.RunID) {
				t.Errorf("request = %+v", request)
			}
			got = append(got, request.JobID)
		})
		if err != nil || given != len(got) {
			t.Fatalf("gave %d, returned %d, err = %v", len(got), given, err)
		}
		// Each run is given once its request is built, so in any order.
		slices.Sort(got)
		return got
	}
	first, rest := assign(), assign()
	wantFirst, wantRest := slices.Sorted(slices.Values(want[:4])), slices.Sorted(slices.Values(want[4:]))
	if fmt.Sprint(first) != fmt.Sprint(wantFirst) || fmt.Sprint(rest) != fmt.Sprint(wantRest) {
		t.Fatalf("assigned %v then %v, want the four oldest %v then %v", first, rest, wantFirst, wantRest)
	}
}

// A run that is refused fails its job, and the runner still gets the others
// claimed with it.
func TestARefusedRunLeavesTheOthersClaimedWithIt(t *testing.T) {
	e := newEngine(t)
	fakeForge(e)
	served := newJob(t, e, jobstore.NewJob{SourceKey: "key:served"})
	unserved := newJob(t, e, jobstore.NewJob{Repo: "codeberg.org/owner/repo", SourceKey: "key:codeberg"})
	queueRuns(t, e)
	var assigned []string
	_, err := e.AssignMany(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}, 5, func(request *runnerv1.RunRequest) {
		assigned = append(assigned, request.JobID)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(assigned) != 1 || assigned[0] != served.ID {
		t.Fatalf("assigned %v, want only the run of %s", assigned, served.ID)
	}
	if message := lastMessage(t, e, unserved.ID); state(t, e, unserved.ID) != jobs.Failed || !strings.Contains(message, "cannot reach the repository") {
		t.Fatalf("the refused job is %s, %q", state(t, e, unserved.ID), message)
	}
}
