// Package jobstore stores jobs, their log and their runs. Its transactions take the job's row
// before the run's.
package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

const (
	EntryRequest = "request"
	EntryComment = "comment"
	EntryReview  = "review"
	EntryCI      = "ci"
	EntryReport  = "report"
	EntryMessage = "message"

	authorJidoka = jobs.Actor

	sourceSchedulePrefix = "schedule:"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrInvalidResumeStep = errors.New("invalid resume step")
	ErrInvalidBudget     = errors.New("invalid budget")
)

type Store struct {
	db       *database.DB
	bind     func(conn) queries
	pool     queries
	now      func() time.Time
	onChange func(job, run string)
	onOutput func(job, run string)
	tracing  bool
	observer Observer
}

func New(db *database.DB) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), now: time.Now}
}

func (s *Store) SetClock(now func() time.Time) { s.now = now }

// Now is the time that the store writes, so whoever drives it needs no second clock.
func (s *Store) Now() time.Time { return s.now() }

// OnChange sets a hook that runs on the committing goroutine, so it must return
// quickly. Set it before the store is used, because it does not synchronise.
func (s *Store) OnChange(hook func(job, run string)) { s.onChange = hook }

// OnOutput sets a hook that runs on the goroutine that ingests the events, so
// it must return quickly. Set it before the store is used: it does not
// synchronise.
func (s *Store) OnOutput(hook func(job, run string)) { s.onOutput = hook }

// A job made while tracing is off is never traced (ADR 0011). Set it before the store is used,
// because it does not synchronise.
func (s *Store) SetTracing(on bool) { s.tracing = on }

type change struct{ job, run string }

type transaction struct {
	queries
	Tx        *sql.Tx
	changes   *[]change
	committed *[]func()
}

func (t transaction) changed(job, run string) { *t.changes = append(*t.changes, change{job, run}) }

func (s *Store) inTx(ctx context.Context, work func(transaction) error) error {
	var changes []change
	var committed []func()
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		changes, committed = nil, nil
		return work(transaction{s.bind(tx), tx, &changes, &committed})
	})
	if err != nil {
		return err
	}
	if s.onChange != nil {
		for _, c := range changes {
			s.onChange(c.job, c.run)
		}
	}
	for _, do := range committed {
		do()
	}
	return nil
}

func (s *Store) inTxReadOnly(ctx context.Context, work func(transaction) error) error {
	var changes []change
	var committed []func()
	return s.db.InTxReadOnly(ctx, func(tx *sql.Tx) error { return work(transaction{s.bind(tx), tx, &changes, &committed}) })
}
