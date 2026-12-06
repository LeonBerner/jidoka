package identity

import (
	"context"
	"database/sql"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

// fleet records the runners identity asked to forget, and fails with err.
type fleet struct {
	forgotten []string
	err       error
}

func (f *fleet) ForgetRunner(_ context.Context, _ *sql.Tx, name string) error {
	f.forgotten = append(f.forgotten, name)
	return f.err
}

// q runs the hand-written SQL that tests use to set up and inspect tables.
func (s *Store) q() database.Querier { return s.db.Q() }

func openStore(t *testing.T) *Store {
	t.Helper()
	store, _ := openStoreWithRunners(t)
	return store
}

func openStoreWithRunners(t *testing.T) (*Store, *fleet) {
	t.Helper()
	runners := &fleet{}
	return New(databasetest.Open(t), runners), runners
}
