package database_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

func TestTheOptionsColumnReplacesTheOldOnesInADatabaseWithRows(t *testing.T) {
	migrateTo := func(t *testing.T, db *sql.DB, dialect goose.Dialect, dir string, version int64) {
		t.Helper()
		provider, err := goose.NewProvider(dialect, db, os.DirFS(dir), goose.WithDisableGlobalRegistry(true))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(t.Context(), version); err != nil {
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, driver, dsn string, dialect goose.Dialect, dir string) {
		t.Helper()
		db, err := sql.Open(driver, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		migrateTo(t, db, dialect, dir, 57)
		for _, statement := range []string{
			`INSERT INTO jobs(id, source, repo, title, state, agent, harness, model, effort, advisor, created_by, created_at, updated_at) VALUES('j_1', 'api', 'owner/app', 'T', 'done', 'default', 'claude', 'opus', 'high', 'fable', 'alice', 't', 't')`,
			`INSERT INTO automations(name, repo, pipeline, prompt, harness, model, effort, advisor, created_by, created_at, updated_at) VALUES('audit', 'owner/app', 'default', 'Audit.', 'codex', '', 'high', '', 'alice', 't', 't')`,
		} {
			if _, err := db.ExecContext(t.Context(), statement); err != nil {
				t.Fatal(err)
			}
		}
		migrateTo(t, db, dialect, dir, 58)
		for _, query := range []string{`SELECT title, agent_options FROM jobs`, `SELECT prompt, agent_options FROM automations`} {
			var kept, options string
			if err := db.QueryRowContext(t.Context(), query).Scan(&kept, &options); err != nil || kept == "" || options != "" {
				t.Errorf("%s = %q and %q, err = %v, want the row with no options", query, kept, options, err)
			}
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		check(t, "sqlite", databasetest.SQLitePath(t), goose.DialectSQLite3, "migrations/sqlite")
	})
	t.Run("postgres", func(t *testing.T) {
		check(t, "pgx", databasetest.PostgresSchema(t, databasetest.RequirePostgres(t)), goose.DialectPostgres, "migrations/postgres")
	})
}
