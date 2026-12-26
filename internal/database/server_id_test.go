package database_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
)

// A segment of an ID in the Program Status Protocol has at most 32 characters.
var serverIDShape = regexp.MustCompile(`^[a-z0-9]{16,32}$`)

func newAddress(t *testing.T) string {
	t.Helper()
	if postgres := strings.TrimSpace(os.Getenv(databasetest.Env)); postgres != "" {
		return databasetest.PostgresDatabase(t, postgres)
	}
	return databasetest.SQLitePath(t)
}

func serverIDAt(t *testing.T, address string) string {
	t.Helper()
	db, err := database.Open(address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id, err := db.ServerID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !serverIDShape.MatchString(id) {
		t.Fatalf("server ID = %q, want 16 to 32 characters of a to z and 0 to 9", id)
	}
	return id
}

func TestAServerKeepsItsIDWhenItStartsAgain(t *testing.T) {
	address := newAddress(t)
	first := serverIDAt(t, address)
	if second := serverIDAt(t, address); second != first {
		t.Fatalf("server ID = %q at the second start, want %q as at the first", second, first)
	}
}

func TestTwoServersOnOneMachineHaveDifferentIDs(t *testing.T) {
	if first, second := serverIDAt(t, newAddress(t)), serverIDAt(t, newAddress(t)); first == second {
		t.Fatalf("two new databases have the server ID %q, want one of its own for each", first)
	}
}

func TestADatabaseThatMovesKeepsItsServerID(t *testing.T) {
	from := databasetest.SQLitePath(t)
	id := serverIDAt(t, from)
	to := filepath.Join(t.TempDir(), "elsewhere.db")
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if moved := serverIDAt(t, to); moved != id {
		t.Fatalf("server ID = %q after the move, want %q", moved, id)
	}
}

func TestAnOlderDatabaseGetsAServerIDAndKeepsIt(t *testing.T) {
	const beforeServerIDs = 58
	check := func(t *testing.T, driver, address string, dialect goose.Dialect, dir string) {
		t.Helper()
		older, err := sql.Open(driver, address)
		if err != nil {
			t.Fatal(err)
		}
		defer older.Close()
		provider, err := goose.NewProvider(dialect, older, os.DirFS(dir), goose.WithDisableGlobalRegistry(true))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(t.Context(), beforeServerIDs); err != nil {
			t.Fatal(err)
		}
		if err := older.Close(); err != nil {
			t.Fatal(err)
		}
		id := serverIDAt(t, address)
		if again := serverIDAt(t, address); again != id {
			t.Fatalf("server ID = %q at the next start, want %q", again, id)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		check(t, "sqlite", databasetest.SQLitePath(t), goose.DialectSQLite3, "migrations/sqlite")
	})
	t.Run("postgres", func(t *testing.T) {
		check(t, "pgx", databasetest.PostgresSchema(t, databasetest.RequirePostgres(t)), goose.DialectPostgres, "migrations/postgres")
	})
}

func TestServersThatStartAtOnceOnOneDatabaseAgreeOnTheID(t *testing.T) {
	const servers = 6
	agree := func(t *testing.T, serverID func() (string, error)) {
		t.Helper()
		ids, errs := make([]string, servers), make([]error, servers)
		start := make(chan struct{})
		var asked sync.WaitGroup
		for i := range servers {
			asked.Go(func() {
				<-start
				ids[i], errs[i] = serverID()
			})
		}
		close(start)
		asked.Wait()
		for i, id := range ids {
			if errs[i] != nil || !serverIDShape.MatchString(id) || id != ids[0] {
				t.Fatalf("server IDs = %q, errors = %v, want one ID for all", ids, errs)
			}
		}
	}
	t.Run("postgres, a new database", func(t *testing.T) {
		address := databasetest.PostgresDatabase(t, databasetest.RequirePostgres(t))
		agree(t, func() (string, error) {
			db, err := database.Open(address)
			if err != nil {
				return "", err
			}
			defer db.Close()
			return db.ServerID(t.Context())
		})
	})
	// Two first starts at once on one SQLite file cannot both migrate it, so each one opens it in turn.
	t.Run("sqlite, a database that no server asked for its ID", func(t *testing.T) {
		address := databasetest.SQLitePath(t)
		opened := make(chan *database.DB, servers)
		for range servers {
			db, err := database.Open(address)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			opened <- db
		}
		agree(t, func() (string, error) { return (<-opened).ServerID(t.Context()) })
	})
}
