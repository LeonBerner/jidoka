package database_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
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

func TestOpenRefusesADatabaseAheadOfItsMigrations(t *testing.T) {
	path := databasetest.SQLitePath(t)
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = databasetest.SQL(db).ExecContext(t.Context(), `INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, 1)`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if db, err := database.Open(path); err == nil {
		db.Close()
		t.Fatal("opened a database at a schema version past this build's migrations")
	} else if !strings.Contains(err.Error(), "schema version 99999") {
		t.Fatalf("error does not name the database's version: %v", err)
	}
}

func TestSQLiteFilesAreReadableOnlyByTheirOwner(t *testing.T) {
	for _, tc := range []struct {
		name string
		// leftover makes the files before Open, readable by anyone.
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

// A burst that uses every connection the pool may open leaves them all idle for
// the next, rather than closing all but a few (#528).
func TestPostgresKeepsItsConnectionsBetweenBursts(t *testing.T) {
	dsn := databasetest.PostgresDSN(t, databasetest.RequirePostgres(t))
	t.Setenv(database.DatabaseMaxOpenConnsEnv, "4")
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pool := db.Pool()
	for range 2 {
		var held []*sql.Conn
		for range 4 {
			conn, err := pool.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			held = append(held, conn)
		}
		for _, conn := range held {
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if stats := pool.Stats(); stats.Idle != 4 || stats.MaxIdleClosed != 0 {
			t.Fatalf("after a burst of 4: %d idle, %d closed for too many idle; want 4 and 0", stats.Idle, stats.MaxIdleClosed)
		}
	}
}
