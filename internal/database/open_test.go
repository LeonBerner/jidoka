package database_test

import (
	"os"
	"path/filepath"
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

func TestSQLiteFilesAreReadableOnlyByTheirOwner(t *testing.T) {
	for _, tc := range []struct {
		name string
		// leftover makes the database's files before Open, readable by anyone.
		leftover bool
	}{
		{name: "a new database"},
		{name: "a database others could read", leftover: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := databasetest.SQLitePath(t)
			files := []string{path, path + "-wal", path + "-shm"}
			if tc.leftover {
				for _, name := range files {
					if err := os.WriteFile(name, nil, 0o644); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(name, 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			db, err := database.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, name := range files {
				info, err := os.Stat(name)
				if err != nil {
					t.Fatal(err)
				}
				if mode := info.Mode().Perm(); mode != 0o600 {
					t.Errorf("%s has mode %o, want 600", filepath.Base(name), mode)
				}
			}
		})
	}
}
