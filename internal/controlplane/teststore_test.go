package controlplane

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// The database is a fresh SQLite one by default, or an isolated per-test
// PostgreSQL schema when TEST_POSTGRES_URL is set.
func openTestStores(t *testing.T) Stores {
	t.Helper()
	return storesOn(t, databasetest.Open(t))
}

func storesOn(t *testing.T, db *database.DB) Stores {
	t.Helper()
	runs := runstore.New(db)
	store := jobstore.New(db, runs)
	runners := fleet.New(db, runs)
	return Stores{Workflows: workflowsPath(t), Jobs: store, Runs: runs, Leases: database.NewLeases(db), Identity: identity.New(db, runners), Fleet: runners, Factory: factory.NewStore(db, store), Database: db}
}

// workflows is a SQLite file that DBOS made its tables in. Under the race detector, making them
// takes most of a fixture's time, and every Server makes them in its Workflows database.
var workflows = databasetest.NewTemplate(func(path string) error {
	durable, err := engine.NewDurable(engine.New(engine.Options{}), path)
	if err != nil {
		return err
	}
	return durable.Close()
})

// workflowsPath is a copy of workflows in the test's directory, for Stores.Workflows.
func workflowsPath(t *testing.T) string {
	t.Helper()
	path := databasetest.SQLitePath(t)
	workflows.Copy(t, path)
	return path
}
