package controlplane

import (
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func newTestHandout(kind string) *runHandout {
	return &runHandout{kind: kind, nudges: make(chan struct{}, 1)}
}

func nudged(h *runHandout) bool {
	select {
	case <-h.nudges:
		return true
	default:
		return false
	}
}

func TestOnlyMaxLookersOfOneKindLookAtOnce(t *testing.T) {
	var l lookers
	var looking []*runHandout
	for range maxLookers {
		h := newTestHandout("steps")
		if !l.enter(h) {
			t.Fatalf("looker %d of %d was kept from looking", len(looking)+1, maxLookers)
		}
		looking = append(looking, h)
	}
	kept := newTestHandout("steps")
	if l.enter(kept) {
		t.Fatal("a looker past maxLookers looked")
	}
	if other := newTestHandout("gpu"); !l.enter(other) {
		t.Fatal("lookers of one kind kept a runner of another from looking")
	}

	l.leave(looking[0], false)
	if nudged(kept) {
		t.Fatal("a looker whose runner has a free slot nudged a kept stream")
	}
	l.leave(looking[1], true)
	if !nudged(kept) {
		t.Fatal("a looker whose runner is full nudged no kept stream")
	}
	l.leave(looking[2], true)
	if nudged(kept) {
		t.Fatal("a kept stream was nudged twice")
	}
	if !l.enter(kept) {
		t.Fatal("a nudged stream could not look")
	}
}

func TestAStreamThatEndedIsNeverNudged(t *testing.T) {
	var l lookers
	var looking []*runHandout
	for range maxLookers {
		h := newTestHandout("steps")
		l.enter(h)
		looking = append(looking, h)
	}
	ended := newTestHandout("steps")
	l.enter(ended)
	l.forget(ended)
	l.leave(looking[0], true)
	if nudged(ended) {
		t.Fatal("a stream that ended was nudged")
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
