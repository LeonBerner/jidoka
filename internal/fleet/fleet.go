// Package fleet stores the runners: the machines and clusters that ask the
// control plane for work, and what each last said about itself.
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
	ErrNotFound         = errors.New("not found")
	ErrRunnerBusy       = errors.New("the runner has running jobs")
	ErrRunnerOnline     = errors.New("the runner is online")
	ErrBeyondFirstHello = errors.New("the runner claims more than its first hello did")
)

type Runs interface {
	// RunningOn runs in tx, so the count and the removal after it are one atomic
	// step.
	RunningOn(ctx context.Context, tx *sql.Tx, runner string) (int, error)
}

type Runner struct {
	Name      string
	Kind      string
	Harnesses []string
	Labels    []string
	Isolation runnerv1.Isolation
	// With Probed, a list with no agent harness means that the runner has none.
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

func New(db *database.DB, runs Runs) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), runs: runs, now: time.Now}
}

func (s *Store) SetClock(now func() time.Time) { s.now = now }
