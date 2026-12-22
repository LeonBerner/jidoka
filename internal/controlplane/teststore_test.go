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
	scorestore "github.com/LeonBerner/jidoka/internal/scores/store"
)

func openTestStores(t *testing.T) Stores {
	t.Helper()
	return storesOn(t, databasetest.Open(t))
}

func storesOn(t *testing.T, db *database.DB) Stores {
	t.Helper()
	runs := runstore.New(db)
	store := jobstore.New(db, runs)
	runners := fleet.New(db, runs)
	return Stores{Workflows: workflowsPath(t), Jobs: store, Runs: runs, Leases: database.NewLeases(db), Identity: identity.New(db, runners), Fleet: runners, Factory: factory.NewStore(db, store), Scores: scorestore.New(db), Database: db}
}

var workflows = databasetest.NewTemplate(func(path string) error {
	durable, err := engine.NewDurable(engine.New(engine.Options{}), path)
	if err != nil {
		return err
	}
	return durable.Close()
})

func workflowsPath(t *testing.T) string {
	t.Helper()
	path := databasetest.SQLitePath(t)
	workflows.Copy(t, path)
	return path
}
