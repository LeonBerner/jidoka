package planetest

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	lessonstore "github.com/LeonBerner/jidoka/internal/lessons/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

var installed = databasetest.NewTemplate(func(path string) error {
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	durable, err := engine.NewDurable(engine.New(engine.Options{}), path)
	if err != nil {
		return errors.Join(err, db.Close())
	}
	return errors.Join(durable.Close(), db.Close())
})

// InstallSQLite writes a database to path that a control plane ran on once, so
// a start on it skips the migrations.
func InstallSQLite(t testing.TB, path string) {
	t.Helper()
	installed.Copy(t, path)
}

// OpenStores is for a control plane that a test makes itself.
func OpenStores(t testing.TB) controlplane.Stores {
	t.Helper()
	return openStores(t, false)
}

// openStores keeps the workflows of a test on PostgreSQL in a SQLite file,
// because DBOS has one schema for a whole PostgreSQL database.
func openStores(t testing.TB, sqlite bool) controlplane.Stores {
	t.Helper()
	path := databasetest.SQLitePath(t)
	InstallSQLite(t, path)
	address := path
	if postgres := strings.TrimSpace(os.Getenv(databasetest.Env)); postgres != "" && !sqlite {
		address = databasetest.PostgresDSN(t, postgres)
	}
	db, err := database.Open(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return StoresOn(db, path)
}

// StoresOn wires the stores of a control plane as jidoka start does.
func StoresOn(db *database.DB, workflows string) controlplane.Stores {
	runs := runstore.New(db)
	jobs := jobstore.New(db, runs)
	runners := fleet.New(db, runs)
	return controlplane.Stores{
		Workflows: workflows, Jobs: jobs, Runs: runs, Leases: database.NewLeases(db), Identity: identity.New(db, runners),
		Fleet: runners, Factory: factory.NewStore(db, jobs), Lessons: lessonstore.New(db), Database: db,
	}
}

func setClock(stores controlplane.Stores, now func() time.Time) {
	for _, store := range []interface{ SetClock(func() time.Time) }{stores.Jobs, stores.Runs, stores.Leases, stores.Identity, stores.Fleet, stores.Factory, stores.Lessons} {
		store.SetClock(now)
	}
}
