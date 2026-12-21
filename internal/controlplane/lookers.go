package controlplane

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const maxLookers = 4

// lookers lets at most maxLookers woken streams of one runner kind look for a
// run at once. Without the cap, a burst of queued runs wakes every stream, and
// their looks fill the database pool that the claims need. A skipped stream
// waits for a looker whose runner is full to nudge it, so a queued run still
// finds a runner.
type lookers struct {
	mu    sync.Mutex
	kinds map[string]*kindLookers
}

type kindLookers struct {
	looking int
	skipped map[*runHandout]struct{}
}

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

func (l *lookers) forget(h *runHandout) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if k := l.kinds[h.kind]; k != nil {
		delete(k.skipped, h)
	}
}

// runnerKind must hold every field of the hello that Assign reads, because
// runners of one kind must be able to take the same runs.
func runnerKind(hello runnerv1.Hello) string {
	labels, harnesses := slices.Sorted(slices.Values(hello.Labels)), slices.Sorted(slices.Values(hello.Harnesses))
	return strings.Join(labels, ",") + "\x00" + strings.Join(harnesses, ",") + "\x00" + strconv.Itoa(int(hello.Isolation)) + "\x00" + strconv.FormatBool(hello.Probed)
}
