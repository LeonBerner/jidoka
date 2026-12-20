package engine

import (
	"fmt"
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
	first, err := e.AssignMany(t.Context(), "runner-1", hello, 4)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := e.AssignMany(t.Context(), "runner-1", hello, 4)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, request := range append(first, rest...) {
		if request.Pipeline != "default" || !runnerv1.ValidRunID(request.RunID) {
			t.Fatalf("request = %+v", request)
		}
		got = append(got, request.JobID)
	}
	if len(first) != 4 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("assigned %v then %d more, want 4 then the rest, oldest first: %v", got[:len(first)], len(rest), want)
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
	assigned, err := e.AssignMany(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(assigned) != 1 || assigned[0].JobID != served.ID {
		t.Fatalf("assigned %+v, want only the run of %s", assigned, served.ID)
	}
	if message := lastMessage(t, e, unserved.ID); state(t, e, unserved.ID) != jobs.Failed || !strings.Contains(message, "cannot reach the repository") {
		t.Fatalf("the refused job is %s, %q", state(t, e, unserved.ID), message)
	}
}
