package database_test

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

func TestPostgresMigrationsIdempotent(t *testing.T) {
	dsn := databasetest.PostgresDSN(t, databasetest.RequirePostgres(t))
	first, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	applied := func() int {
		t.Helper()
		var count int
		if err := databasetest.SQL(first).QueryRowContext(t.Context(), `SELECT COUNT(*) FROM goose_db_version`).Scan(&count); err != nil {
			t.Fatalf("count applied migrations: %v", err)
		}
		return count
	}
	before := applied()
	second, err := database.Open(dsn)
	if err != nil {
		t.Fatalf("second Open on same schema: %v", err)
	}
	defer second.Close()
	if after := applied(); after != before {
		t.Fatalf("second Open applied migrations again: %d rows, then %d", before, after)
	}
}
