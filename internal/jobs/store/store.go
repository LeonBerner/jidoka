// Package jobstore stores jobs and their log, and records what the job and run lifecycles decide.
// The tables `jobs` and `human_touches` are projections of the job event log (projection.go). A
// job's runs live in the runs store. The transactions that change a job and its runs together are
// here, and take the job's row before the run's.
package jobstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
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
	runs     *runstore.Store
	bind     func(conn) queries
	pool     queries
	now      func() time.Time
	onChange func(job, run string)
	tracing  bool
	observer Observer
}

func New(db *database.DB, runs *runstore.Store) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, runs: runs, bind: bind, pool: bind(db.Pool()), now: time.Now}
}

// SetClock replaces the store's clock, and its runs store's, so that one clock
// governs a test. Tests use it.
func (s *Store) SetClock(now func() time.Time) {
	s.now = now
	s.runs.SetClock(now)
}

// OnChange calls hook after a transaction commits a change to a job's event
// log, a run's lifecycle or a job's deletion. It gives the job's ID and the
// run's, or "" when no run changed. A transaction that rolls back calls it
// never. hook runs on the committing goroutine, so it must return quickly. Set
// it before the store is used, because it does not synchronise.
func (s *Store) OnChange(hook func(job, run string)) { s.onChange = hook }

// SetTracing makes each job the store creates from now on a traced job. Such a job gets a random
// trace ID, and owes spans to the outbox (ADR 0011). A job made while tracing is off is never
// traced. Set it before the store is used, because it does not synchronise.
func (s *Store) SetTracing(on bool) { s.tracing = on }

// change is one job, and the run of it that changed, if any.
type change struct{ job, run string }

// transaction is one database transaction. The job statements run on it
// through the embedded queries, and the runs store takes Tx, the transaction
// itself. changes collects what OnChange reports once the transaction commits,
// and committed what else runs then.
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

func randomHex(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}
