package factory

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

var (
	// ErrNotFound means no automation or snapshot matches.
	ErrNotFound = errors.New("not found")
	// ErrAutomationExists means an automation with that name is saved already.
	ErrAutomationExists = errors.New("an automation with this name already exists")
)

// Runs is the part of the run data that the factory asks about: which
// snapshots queued or running runs still use, which decides what a prune may
// delete.
type Runs interface {
	// SnapshotsInUse lists the hashes of the snapshots that queued or running
	// runs were queued with, inside the factory's transaction tx.
	SnapshotsInUse(ctx context.Context, tx *sql.Tx) ([]string, error)
}

// Store keeps what a deployment saves about its factory in the database: the
// automations and projects added in the web app, and the snapshot of the
// factory that each run was queued with. It owns the automations, projects and
// factory_snapshots tables, and no other module reads or writes them. The
// factory files themselves are read from disk by Load.
type Store struct {
	db   *database.DB
	bind func(conn) queries
	pool queries
	runs Runs
	now  func() time.Time
}

// NewStore returns the store of the factory in db. The caller opened db and
// closes it.
func NewStore(db *database.DB, runs Runs) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), runs: runs, now: time.Now}
}

// SetClock replaces the store's clock. Tests use it.
func (s *Store) SetClock(now func() time.Time) { s.now = now }
