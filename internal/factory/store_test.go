package factory

import (
	"context"
	"database/sql"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

type runs []string

func (r runs) SnapshotsInUse(context.Context, *sql.Tx) ([]string, error) { return r, nil }

func openStore(t *testing.T, inUse runs) (*Store, *database.DB) {
	t.Helper()
	db := databasetest.Open(t)
	return NewStore(db, inUse), db
}
