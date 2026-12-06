package controlplane

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

// openTestStores opens the modules the control plane serves on one fresh
// SQLite database by default, or on an isolated per-test PostgreSQL schema when
// TEST_POSTGRES_URL is set.
func openTestStores(t *testing.T) Stores {
	t.Helper()
	db := databasetest.Open(t)
	store := tickets.New(db)
	runners := fleet.New(db, store)
	return Stores{Tickets: store, Leases: database.NewLeases(db), Identity: identity.New(db, runners), Fleet: runners, Factory: factory.NewStore(db, store)}
}
