package controlplane

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func TestALookThatFoundNoRunSparesItsKindOnlyUntilTheNextChange(t *testing.T) {
	var looks emptyLooks
	if looks.foundNoneSince("steps", 0) {
		t.Fatal("a kind that never looked is spared")
	}
	looks.foundNone("steps", 3)
	for heard, want := range map[uint64]bool{2: true, 3: true, 4: false} {
		if got := looks.foundNoneSince("steps", heard); got != want {
			t.Errorf("foundNoneSince(steps, %d) = %v, want %v", heard, got, want)
		}
	}
	if looks.foundNoneSince("gpu", 3) {
		t.Error("a look by one kind spares another")
	}
	// A look that began earlier and ended later says nothing newer.
	looks.foundNone("steps", 1)
	if !looks.foundNoneSince("steps", 3) {
		t.Error("an older look took back a newer one")
	}
}

func TestARunnersKindIsWhatDecidesTheRunsItMayTake(t *testing.T) {
	base := runnerv1.Hello{Harnesses: []string{"claude", runnerv1.StepsHarness}, Labels: []string{"gpu", "linux"}}
	same := base
	same.Harnesses, same.Labels = []string{runnerv1.StepsHarness, "claude"}, []string{"linux", "gpu"}
	same.Kind, same.Slots, same.WarmWorkspaces = "other", 9, true
	if runnerKind(same) != runnerKind(base) {
		t.Error("the order of labels or harnesses, or what a claim does not read, changed the kind")
	}
	for name, change := range map[string]func(*runnerv1.Hello){
		"labels":    func(h *runnerv1.Hello) { h.Labels = []string{"gpu"} },
		"harnesses": func(h *runnerv1.Hello) { h.Harnesses = []string{runnerv1.StepsHarness} },
		"isolation": func(h *runnerv1.Hello) { h.Isolation++ },
		"probed":    func(h *runnerv1.Hello) { h.Probed = true },
	} {
		other := base
		change(&other)
		if runnerKind(other) == runnerKind(base) {
			t.Errorf("runners whose %s differ share a kind", name)
		}
	}
}

// Runners of one kind that wait while the queue is empty each get one of the
// runs queued after, though a look of one of them found the queue empty.
func TestRunnersOfOneKindEachGetARunQueuedAfterAnEmptyLook(t *testing.T) {
	f := newFixture(t)
	first := f.welcomed(t, f.token, stepsHello)
	second := f.welcomed(t, f.newToken(t, "runner-2", identity.RoleRunner), stepsHello)
	first.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	second.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	first.quiet(100 * time.Millisecond)
	jobs := map[string]bool{}
	for _, key := range []string{"a", "b"} {
		jobs[f.queueJob(t, key).ID] = true
	}
	for _, stream := range []*testStream{first, second} {
		run := stream.receive(f.server.runnerBackstop / 2).Run
		if run == nil || !jobs[run.JobID] {
			t.Fatalf("run = %+v, want one of jobs %v", run, jobs)
		}
		delete(jobs, run.JobID)
	}
}
