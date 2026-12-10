package controlplane

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// openTestStores opens the modules the control plane serves on one fresh
// SQLite database by default, or on an isolated per-test PostgreSQL schema when
// TEST_POSTGRES_URL is set.
func openTestStores(t *testing.T) Stores {
	t.Helper()
	return storesOn(t, databasetest.Open(t))
}

// storesOn is the modules the control plane serves, on db.
func storesOn(t *testing.T, db *database.DB) Stores {
	t.Helper()
	runs := runstore.New(db)
	store := jobstore.New(db, runs)
	runners := fleet.New(db, runs)
	return Stores{Workflows: databasetest.SQLitePath(t), Jobs: store, Runs: runs, Leases: database.NewLeases(db), Identity: identity.New(db, runners), Fleet: runners, Factory: factory.NewStore(db, store)}
}
