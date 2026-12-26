package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/identity"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

func TestAStartOnPostgreSQLMakesNoTokenForTheCommands(t *testing.T) {
	address := databasetest.PostgresDatabase(t, databasetest.RequirePostgres(t))
	t.Setenv(config.DatabaseURLEnv, address)
	found := prepare(t, options{})
	db, err := database.Open(address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := jobstore.New(db)
	listen := freeAddress(t)
	c := &crashable{configPath: found.writeConfig(t, options{}, listen), system: &system{db: db, store: store, log: &lockedBuffer{}, address: listen}}

	c.start(t)
	c.stop()

	if tokens, err := identity.New(db, fleet.New(db, store)).ListTokens(t.Context()); err != nil || len(tokens) != 0 {
		t.Errorf("tokens = %+v, err = %v; want none", tokens, err)
	}
	if _, err := os.Lstat(filepath.Join(found.root, ".tsune", "commands.token")); !os.IsNotExist(err) {
		t.Errorf("err = %v, want no token file", err)
	}
}
