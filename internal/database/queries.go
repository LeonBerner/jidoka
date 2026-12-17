package database

import (
	"github.com/LeonBerner/jidoka/internal/database/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/database/internal/sqlitedb"
)

// The statements the database runs, the ones on its leader leases, are written
// once in queries/shared.sql and generated for each engine by sqlc. postgresdb
// aliases sqlitedb's types, so one interface fits both packages and no method
// branches on the engine. The names below come from sqlitedb only because it is
// the package the others alias.
type (
	queries = sqlitedb.Querier
	// conn is a pool or a transaction.
	conn = sqlitedb.DBTX
)

func bind(engine Engine) func(conn) queries {
	if engine == Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}
