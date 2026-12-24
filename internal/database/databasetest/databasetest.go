package databasetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
		return open(t, PostgresDSN(t, pgURL))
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
