package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// module lays out a Go module with the two packages sqlc would generate.
func module(t *testing.T, sqlite, postgres map[string]string) (sqliteDir, postgresDir string) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{"go.mod": "module example.com/app\n\ngo 1.26\n"}
	for name, text := range sqlite {
		files["db/sqlitedb/"+name] = text
	}
	for name, text := range postgres {
		files["db/postgresdb/"+name] = text
	}
	for name, text := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "db/sqlitedb"), filepath.Join(root, "db/postgresdb")
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

const (
	sqliteModels = `package sqlitedb

import "database/sql"

type User struct {
	ID    string
	Email sql.NullString
}
`
	sqliteQueries = `package sqlitedb

import (
	"context"
	"database/sql"
)

type ListUsersRow struct {
	ID   string
	Seen sql.NullString
}

func (q *Queries) ListUsers(ctx context.Context) ([]ListUsersRow, error) { return nil, nil }
`
	sqliteDB = `package sqlitedb

type DBTX interface{}

type Queries struct{ db DBTX }

type Querier interface{}
`
	postgresDB = `package postgresdb

type DBTX interface{}

type Queries struct{ db DBTX }
`
)

func TestShareAliasesEveryStructAndProvesTheInterface(t *testing.T) {
	sqliteDir, postgresDir := module(t,
		map[string]string{"models.go": sqliteModels, "queries.sql.go": sqliteQueries, "db.go": sqliteDB},
		map[string]string{
			"db.go":     postgresDB,
			"models.go": strings.ReplaceAll(sqliteModels, "sqlitedb", "postgresdb"),
			"queries.sql.go": strings.ReplaceAll(sqliteQueries, "sqlitedb", "postgresdb") + `
func other(row ListUsersRow) sql.NullString { return row.Seen }
`,
		})

	if err := share(sqliteDir, postgresDir); err != nil {
		t.Fatal(err)
	}

	if got, want := read(t, postgresDir, "models.go"), `package postgresdb

import (
	"example.com/app/db/sqlitedb"
)

type User = sqlitedb.User
`; got != want {
		t.Errorf("models.go:\n%s\nwant:\n%s", got, want)
	}
	queries := read(t, postgresDir, "queries.sql.go")
	for _, want := range []string{
		"type ListUsersRow = sqlitedb.ListUsersRow",
		`"database/sql"`, // still used outside the struct
		`"context"`,
		`"example.com/app/db/sqlitedb"`,
	} {
		if !strings.Contains(queries, want) {
			t.Errorf("queries.sql.go lacks %s:\n%s", want, queries)
		}
	}
	if db := read(t, postgresDir, "db.go"); db != postgresDB {
		t.Errorf("db.go changed:\n%s", db)
	}
	if shared := read(t, postgresDir, sharedFile); !strings.Contains(shared, "var _ sqlitedb.Querier = (*Queries)(nil)") {
		t.Errorf("%s does not prove the interface:\n%s", sharedFile, shared)
	}
}

func TestShareIsIdempotent(t *testing.T) {
	sqliteDir, postgresDir := module(t,
		map[string]string{"models.go": sqliteModels, "db.go": sqliteDB},
		map[string]string{"models.go": strings.ReplaceAll(sqliteModels, "sqlitedb", "postgresdb"), "db.go": postgresDB})
	if err := share(sqliteDir, postgresDir); err != nil {
		t.Fatal(err)
	}
	first := read(t, postgresDir, "models.go")
	if err := share(sqliteDir, postgresDir); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if again := read(t, postgresDir, "models.go"); again != first {
		t.Errorf("second run changed models.go:\n%s", again)
	}
}

func TestShareNamesAStructThatDiffersBetweenEngines(t *testing.T) {
	sqliteDir, postgresDir := module(t,
		map[string]string{"models.go": sqliteModels, "db.go": sqliteDB},
		map[string]string{
			"models.go": "package postgresdb\n\ntype User struct {\n\tID int32\n}\n",
			"db.go":     postgresDB,
		})
	err := share(sqliteDir, postgresDir)
	if err == nil || !strings.Contains(err.Error(), "type User differs") {
		t.Fatalf("got %v, want an error naming type User", err)
	}
	if strings.Contains(read(t, postgresDir, "models.go"), "sqlitedb") {
		t.Error("a type that differs was rewritten")
	}
}

func TestShareNamesAStructOnlyPostgresHas(t *testing.T) {
	sqliteDir, postgresDir := module(t,
		map[string]string{"models.go": sqliteModels, "db.go": sqliteDB},
		map[string]string{
			"models.go": "package postgresdb\n\ntype Lonely struct{}\n",
			"db.go":     postgresDB,
		})
	err := share(sqliteDir, postgresDir)
	if err == nil || !strings.Contains(err.Error(), "type Lonely is in") {
		t.Fatalf("got %v, want an error naming type Lonely", err)
	}
}
