package identity

import (
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

// The statements identity runs are written once in queries/*.sql and generated
// for each engine by sqlc. postgresdb aliases sqlitedb's types, so one interface
// fits both packages and no store method branches on the engine. The names
// below come from sqlitedb only because it is the package the others alias.
type (
	// queries is every statement identity runs, on one engine's database.
	queries = sqlitedb.Querier
	// conn is what the generated queries run on: a pool or a transaction.
	conn = sqlitedb.DBTX
)

// bind returns the constructor of the generated queries for engine.
func bind(engine database.Engine) func(conn) queries {
	if engine == database.Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}

// transaction is the generated queries on one transaction. querier is the same
// transaction for the Runners port, which still takes hand-written SQL.
type transaction struct {
	queries
	querier database.Querier
}

// found maps the driver's no-rows error to ErrNotFound.
func found(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// orNull is value for a nullable column, and NULL when value is empty.
func orNull(value string) sql.NullString { return sql.NullString{String: value, Valid: value != ""} }

// parseStamp reads a time stored by database.Stamp in a column that is never NULL.
func parseStamp(value string) time.Time {
	return *database.ParseTime(sql.NullString{String: value, Valid: true})
}
