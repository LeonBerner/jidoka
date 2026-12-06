// Package databasetest opens databases for tests.
package databasetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Env names the variable that holds a PostgreSQL URL for tests.
const Env = "TEST_POSTGRES_URL"

// Open returns a fresh migrated database that closes when the test ends. It is
// a PostgreSQL schema of its own when TEST_POSTGRES_URL is set, and a SQLite
// file in the test's directory otherwise.
func Open(t testing.TB) *database.DB {
	t.Helper()
	if pgURL := strings.TrimSpace(os.Getenv(Env)); pgURL != "" {
		return open(t, PostgresDSN(t, pgURL))
	}
	return open(t, SQLitePath(t))
}

// SQLitePath is a path in the test's directory where a SQLite database can go.
func SQLitePath(t testing.TB) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "jidoka.db")
}

// RequirePostgres returns the PostgreSQL URL for tests, and skips the test when
// there is none.
func RequirePostgres(t testing.TB) string {
	t.Helper()
	pgURL := strings.TrimSpace(os.Getenv(Env))
	if pgURL == "" {
		t.Skip(Env + " not set")
	}
	return pgURL
}

// PostgresDSN creates a schema of its own in the database at pgURL, drops it
// when the test ends, and returns a URL whose connections use it.
func PostgresDSN(t testing.TB, pgURL string) string {
	t.Helper()
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	schema := "test_" + hex.EncodeToString(suffix)

	parsed, err := url.Parse(pgURL)
	if err != nil {
		t.Fatalf("parse %s: %v", Env, err)
	}
	config, err := pgx.ParseConfig(pgURL)
	if err != nil {
		t.Fatalf("parse %s: %v", Env, err)
	}
	config.DefaultQueryExecMode = pgx.QueryExecModeExec
	admin := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = admin.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("CREATE SCHEMA %s: %v", schema, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	})

	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// OpenSQLite is Open on SQLite, whatever TEST_POSTGRES_URL says.
func OpenSQLite(t testing.TB) *database.DB {
	t.Helper()
	return open(t, SQLitePath(t))
}

func open(t testing.TB, path string) *database.DB {
	t.Helper()
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
