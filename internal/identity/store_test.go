package identity

import (
	"context"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

// fleet records the runners identity asked to forget, and fails with err.
type fleet struct {
	forgotten []string
	err       error
}

func (f *fleet) ForgetRunner(_ context.Context, _ database.Querier, name string) error {
	f.forgotten = append(f.forgotten, name)
	return f.err
}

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
