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
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

var installed = databasetest.NewTemplate(func(path string) error {
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	jobEngine, err := engine.New(engine.Options{Store: jobstore.New(db), Access: enginetest.Anyone{}})
	if err != nil {
		return errors.Join(err, db.Close())
	}
	durable, err := engine.NewDurable(jobEngine, path)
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
// because the copy of that file has the tables of DBOS already.
func openStores(t testing.TB, sqlite bool) controlplane.Stores {
	t.Helper()
	path := databasetest.SQLitePath(t)
	InstallSQLite(t, path)
	address := path
	if postgres := strings.TrimSpace(os.Getenv(databasetest.Env)); postgres != "" && !sqlite {
		address = databasetest.PostgresDatabase(t, postgres)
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
	jobs := jobstore.New(db)
	runners := fleet.New(db, jobs)
	return controlplane.Stores{
		Workflows: workflows, Jobs: jobs, Leases: database.NewLeases(db), Identity: identity.New(db, runners),
		Fleet: runners, Factory: factory.NewStore(db, jobs), Database: db,
	}
}

func setClock(stores controlplane.Stores, now func() time.Time) {
	for _, store := range []interface{ SetClock(func() time.Time) }{stores.Jobs, stores.Leases, stores.Identity, stores.Fleet, stores.Factory} {
		store.SetClock(now)
	}
}
