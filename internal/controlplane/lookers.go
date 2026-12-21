package controlplane

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// maxLookers is how many streams of runners of one kind look for a run at once
// on this process because a change woke them.
const maxLookers = 4

// lookers keeps the streams that a change woke from all looking the queue over
// at once. Every change wakes every stream that waits for a run, so under a
// burst of queued runs each would look for each run, though only one can take
// it, and the looks would fill the database pool the claims need.
//
// A stream woken while maxLookers of its kind look skips its look and is noted.
// Every looker heard the change too, and looks again on its next wake while
// its runner has a free slot. A looker whose runner has none left wakes a
// stream it kept from looking, so a run left in the queue still finds one.
type lookers struct {
	mu    sync.Mutex
	kinds map[string]*kindLookers
}

type kindLookers struct {
	looking int
	skipped map[*runHandout]struct{}
}

// enter reports whether h may look now. When it may not, h is noted, to be
// nudged once a looker's runner is full.
func (l *lookers) enter(h *runHandout) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kinds == nil {
		l.kinds = map[string]*kindLookers{}
	}
	k := l.kinds[h.kind]
	if k == nil {
		k = &kindLookers{skipped: map[*runHandout]struct{}{}}
		l.kinds[h.kind] = k
	}
	if k.looking >= maxLookers {
		k.skipped[h] = struct{}{}
		return false
	}
	delete(k.skipped, h)
	k.looking++
	return true
}

// leave ends h's look. When h's runner has no free slot left, a run may still
// wait, so it nudges a stream it kept from looking.
func (l *lookers) leave(h *runHandout, full bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := l.kinds[h.kind]
	k.looking--
	if !full {
		return
	}
	for other := range k.skipped {
		delete(k.skipped, other)
		other.nudge()
		return
	}
}

// forget drops a stream that ended.
func (l *lookers) forget(h *runHandout) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if k := l.kinds[h.kind]; k != nil {
		delete(k.skipped, h)
	}
}

// runnerKind is what decides which queued runs a runner may take, as Assign
// reads it from the runner's hello. Runners of one kind can take the same runs.
func runnerKind(hello runnerv1.Hello) string {
	labels, harnesses := slices.Sorted(slices.Values(hello.Labels)), slices.Sorted(slices.Values(hello.Harnesses))
	return strings.Join(labels, ",") + "\x00" + strings.Join(harnesses, ",") + "\x00" + strconv.Itoa(int(hello.Isolation)) + "\x00" + strconv.FormatBool(hello.Probed)
}
