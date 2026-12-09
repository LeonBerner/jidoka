// Package fleet stores the runners: the machines and clusters that ask the
// control plane for work, and what each last said about itself. It owns the
// runners table, and no other module reads or writes it.
package fleet

import (
	"context"
	"database/sql"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
)

var (
	// ErrNotFound means no runner has that name.
	ErrNotFound = errors.New("not found")
	// ErrRunnerBusy means a runner still holds running jobs.
	ErrRunnerBusy = errors.New("the runner has running jobs")
	// ErrRunnerOnline means a runner made contact too recently to remove.
	ErrRunnerOnline = errors.New("the runner is online")
	// ErrBeyondFirstHello means a runner's hello claims a label or isolation
	// its first hello did not.
	ErrBeyondFirstHello = errors.New("the runner claims more than its first hello did")
)

// Runs is the part of the run data that fleet asks about: whether a runner is
// still doing work, which decides whether it can leave the fleet.
type Runs interface {
	// RunningOn counts the runs that runner holds in the running state, inside
	// fleet's transaction tx, so the count and the removal that follows it are
	// one atomic step.
	RunningOn(ctx context.Context, tx *sql.Tx, runner string) (int, error)
}

// Runner is one machine or cluster that asks for work, as it last described
// itself.
type Runner struct {
	Name      string
	Kind      string
	Harnesses []string
	Labels    []string
	// Isolation is how strongly the runner keeps a run from its host.
	Isolation runnerv1.Isolation
	// Probed is true when the runner looked up its harnesses, so a list with
	// no agent harness means it has none, not that it did not say.
	Probed      bool
	Slots       int
	LastContact time.Time
}

type Store struct {
	db   *database.DB
	bind func(conn) queries
	pool queries
	runs Runs
	now  func() time.Time
}

// New returns the store of the fleet in db. The caller opened db and closes it.
func New(db *database.DB, runs Runs) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), runs: runs, now: time.Now}
}

// SetClock replaces the store's clock. Tests use it.
func (s *Store) SetClock(now func() time.Time) { s.now = now }
