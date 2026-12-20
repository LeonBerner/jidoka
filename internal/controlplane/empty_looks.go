package controlplane

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// emptyLooks remembers, for each kind of runner, how many job changes this
// process had heard when it last began a look for a run that found none. A
// change wakes every stream that waits for a run, so without it a burst of
// queued runs has each of them look the queue over for each run, though only
// one can take it.
//
// A change is heard only after it commits, so a look that began once a change
// was heard saw what the change wrote. Another runner of the same kind that a
// change woke need not look again while no change came after the start of a
// look that found nothing: it would find nothing too.
type emptyLooks struct {
	mu sync.Mutex
	at map[string]uint64
}

// foundNone records that a look by a runner of kind, begun when heard changes
// had been heard, found no run.
func (e *emptyLooks) foundNone(kind string, heard uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.at == nil {
		e.at = map[string]uint64{}
	}
	if last, ok := e.at[kind]; !ok || heard > last {
		e.at[kind] = heard
	}
}

// foundNoneSince reports whether a look by a runner of kind that found no run
// began once heard changes had been heard.
func (e *emptyLooks) foundNoneSince(kind string, heard uint64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	last, ok := e.at[kind]
	return ok && last >= heard
}

// runnerKind is what decides which queued runs a runner may take, as Assign
// reads it from the runner's hello. Runners of one kind can take the same runs.
func runnerKind(hello runnerv1.Hello) string {
	labels, harnesses := slices.Sorted(slices.Values(hello.Labels)), slices.Sorted(slices.Values(hello.Harnesses))
	return strings.Join(labels, ",") + "\x00" + strings.Join(harnesses, ",") + "\x00" + strconv.Itoa(int(hello.Isolation)) + "\x00" + strconv.FormatBool(hello.Probed)
}
