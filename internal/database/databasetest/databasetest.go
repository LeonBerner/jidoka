package databasetest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const Env = "TEST_POSTGRES_URL"

const onlyPostgresEnv = "JIDOKA_TEST_ONLY_POSTGRES"

func Open(t testing.TB) *database.DB {
	t.Helper()
	if pgURL := strings.TrimSpace(os.Getenv(Env)); pgURL != "" {
		return open(t, PostgresDatabase(t, pgURL))
	}
	return OpenSQLite(t)
}

func SQLitePath(t testing.TB) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "jidoka.db")
}

func RequirePostgres(t testing.TB) string {
	t.Helper()
	pgURL := strings.TrimSpace(os.Getenv(Env))
	if pgURL == "" {
		t.Skip(Env + " not set")
	}
	return pgURL
}

func PostgresSchema(t testing.TB, pgURL string) string {
	t.Helper()
	schema := create(t, pgURL, "CREATE SCHEMA %s", "DROP SCHEMA IF EXISTS %s CASCADE")
	parsed := parse(t, pgURL)
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// PostgresDatabase keeps the migrations of two tests apart: in one database, a migration that waits for
// another one sleeps for a second at a time.
func PostgresDatabase(t testing.TB, pgURL string) string {
	t.Helper()
	parsed := parse(t, pgURL)
	parsed.Path = "/" + create(t, pgURL, "CREATE DATABASE %s", "DROP DATABASE IF EXISTS %s WITH (FORCE)")
	return parsed.String()
}

func parse(t testing.TB, pgURL string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(pgURL)
	if err != nil {
		t.Fatalf("parse %s: %v", Env, err)
	}
	return parsed
}

func create(t testing.TB, pgURL, up, down string) string {
	t.Helper()
	name := "test_" + strings.ToLower(rand.Text())
	config, err := pgx.ParseConfig(pgURL)
	if err != nil {
		t.Fatalf("parse %s: %v", Env, err)
	}
	config.DefaultQueryExecMode = pgx.QueryExecModeExec
	admin := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = admin.Close() })

	run := func(statement string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := admin.ExecContext(ctx, fmt.Sprintf(statement, name))
		return err
	}
	if err := run(up); err != nil {
		t.Fatalf(up+": %v", name, err)
	}
	t.Cleanup(func() {
		if err := run(down); err != nil {
			t.Logf(down+": %v", name, err)
		}
	})
	return name
}

func OpenSQLite(t testing.TB) *database.DB {
	t.Helper()
	if os.Getenv(onlyPostgresEnv) != "" {
		t.Skip("the test runs on SQLite, and " + onlyPostgresEnv + " is set")
	}
	path := SQLitePath(t)
	migrated.Copy(t, path)
	return open(t, path)
}

var migrated = NewTemplate(func(path string) error {
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	return db.Close()
})

type Template struct {
	file func() ([]byte, error)
}

// prepare must close what it opened, so the whole database is in the one file.
func NewTemplate(prepare func(path string) error) *Template {
	return &Template{file: sync.OnceValues(func() ([]byte, error) {
		directory, err := os.MkdirTemp("", "jidoka-databasetest-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(directory)
		path := filepath.Join(directory, "jidoka.db")
		if err := prepare(path); err != nil {
			return nil, err
		}
		return os.ReadFile(path)
	})}
}

func (template *Template) Copy(t testing.TB, path string) {
	t.Helper()
	body, err := template.file()
	if err != nil {
		t.Fatalf("make the template database: %v", err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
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
