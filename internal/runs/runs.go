// Package runs is the lifecycle of a run: one attempt to carry out a job on a
// runner. Decide is the whole state table. It does no I/O: storage loads a
// run, asks Decide what becomes of it, and records the answer.
package runs

import (
	"errors"
	"fmt"
)

type State string

const (
	// Queued waits for a runner to claim it.
	Queued State = "queued"
	// Running is held by a runner under a lease.
	Running State = "running"
	// Waiting stopped at a gate with a saved checkpoint. A later run resumes it.
	Waiting State = "waiting"
	// Succeeded ran every step.
	Succeeded State = "succeeded"
	// Failed stopped at a step that failed, or never started.
	Failed State = "failed"
	// Cancelled was stopped by a person, or before it was claimed: by a person,
	// or because no runner claimed it within its queue timeout.
	Cancelled State = "cancelled"
	// TimedOut ran past its deadline.
	TimedOut State = "timed_out"
	// Interrupted lost its runner. Its job queues another run.
	Interrupted State = "interrupted"
)

var States = []State{Queued, Running, Waiting, Succeeded, Failed, Cancelled, TimedOut, Interrupted}

func (s State) Active() bool { return s == Queued || s == Running }

// Reportable reports whether a runner may say a run ended in s.
func (s State) Reportable() bool {
	switch s {
	case Succeeded, Failed, Cancelled, TimedOut, Waiting:
		return true
	}
	return false
}

type Run struct {
	State State
	// CancelRequested is set once someone cancels a running run. It keeps the
	// run cancelled whatever it reports, so its result never lands on a later
	// run of the same job.
	CancelRequested bool
}

func (r Run) ShouldStop(jobWorking bool) bool { return r.CancelRequested || !jobWorking }

type Event interface{ String() string }

type Claimed struct{}

type LeaseLost struct{}

// Cancel is a person cancelling the run's job.
type Cancel struct{}

type QueueTimedOut struct{}

// Ended is a runner saying the run ended in Reported. Turn says the run's job
// is still working, so the run is its current turn.
type Ended struct {
	Reported State
	Turn     bool
}

func (Claimed) String() string       { return "claimed" }
func (LeaseLost) String() string     { return "lease lost" }
func (Cancel) String() string        { return "cancel" }
func (QueueTimedOut) String() string { return "queue timed out" }
func (e Ended) String() string {
	if e.Turn {
		return fmt.Sprintf("ended %s, its job's turn", e.Reported)
	}
	return fmt.Sprintf("ended %s", e.Reported)
}

var ErrIllegal = errors.New("illegal run transition")

type IllegalError struct {
	From  State
	Event Event
}

func (e *IllegalError) Error() string {
	return fmt.Sprintf("a %s run cannot take %q", e.From, e.Event)
}

func (e *IllegalError) Unwrap() error { return ErrIllegal }

func Decide(run Run, event Event) (Run, error) {
	illegal := &IllegalError{From: run.State, Event: event}
	switch event := event.(type) {
	case Claimed:
		if run.State != Queued {
			return run, illegal
		}
		run.State = Running
	case Cancel:
		switch run.State {
		case Queued:
			run.State = Cancelled
		case Running:
			run.CancelRequested = true
		default:
			return run, illegal
		}
	case QueueTimedOut:
		if run.State != Queued {
			return run, illegal
		}
		run.State = Cancelled
	case LeaseLost:
		if run.State != Running {
			return run, illegal
		}
		run.State = Interrupted
	case Ended:
		if run.State != Running || !event.Reported.Reportable() {
			return run, illegal
		}
		switch {
		case run.CancelRequested:
			run.State = Cancelled
		case event.Reported == Cancelled && event.Turn:
			// Nobody cancelled the job, so its runner stopped. That is a lost runner.
			run.State = Interrupted
		default:
			run.State = event.Reported
		}
	default:
		return run, illegal
	}
	return run, nil
}

// Next is the state every run in from moves to on event, for storage that
// moves many runs at once. It panics when the table has no such move, which
// is a bug in the caller.
func Next(from State, event Event) State {
	next, err := Decide(Run{State: from}, event)
	if err != nil {
		panic(err)
	}
	return next.State
}
