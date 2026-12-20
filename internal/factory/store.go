package factory

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

var (
	ErrNotFound         = errors.New("not found")
	ErrAutomationExists = errors.New("an automation with this name already exists")
)

// SnapshotUser is the data that refers to factory snapshots. This data decides
// what a prune may delete: queued and running runs, and the eval jobs that keep
// a snapshot for every run. The jobs store answers for both.
type SnapshotUser interface {
	// SnapshotsInUse lists the hashes of the snapshots it uses, inside the
	// factory's transaction tx.
	SnapshotsInUse(ctx context.Context, tx *sql.Tx) ([]string, error)
}

// Store keeps what a deployment saves about its factory in the database. The
// factory files themselves are read from disk by Load.
type Store struct {
	db    *database.DB
	bind  func(conn) queries
	pool  queries
	users SnapshotUser
	now   func() time.Time
}

// NewStore leaves closing db to the caller.
func NewStore(db *database.DB, users SnapshotUser) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), users: users, now: time.Now}
}

// SetClock is for tests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }
