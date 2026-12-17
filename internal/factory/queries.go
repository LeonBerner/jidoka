package factory

import (
	"database/sql"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
)

// The statements the store runs are written once in queries/shared.sql and
// generated for each engine by sqlc. postgresdb aliases sqlitedb's types, so
// one interface fits both packages and no store method branches on the engine.
// The names below come from sqlitedb only because it is the package the others
// alias.
type (
	queries = sqlitedb.Querier
	// conn is what the generated queries run on: a pool or a transaction.
	conn = sqlitedb.DBTX
)

func bind(engine database.Engine) func(conn) queries {
	if engine == database.Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}

// parseStamp is nil when value is not a time.
func parseStamp(value string) *time.Time {
	return database.ParseTime(sql.NullString{String: value, Valid: true})
}
