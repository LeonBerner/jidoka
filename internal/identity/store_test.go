package identity

import (
	"context"
	"database/sql"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

type fleet struct {
	forgotten []string
	err       error
}

func (f *fleet) ForgetRunner(_ context.Context, _ *sql.Tx, name string) error {
	f.forgotten = append(f.forgotten, name)
	return f.err
}

func (s *Store) q() databasetest.Querier { return databasetest.SQL(s.db) }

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
