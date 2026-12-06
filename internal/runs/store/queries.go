package runstore

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// The statements the store runs are written once in queries/*.sql and generated
// for each engine by sqlc. postgresdb aliases sqlitedb's types, so one
// interface fits both packages and no store method branches on the engine. The
// names below come from sqlitedb only because it is the package the others
// alias.
type (
	// queries is every statement the store runs, on one engine's database.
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

// stamp is a time as every nullable timestamp column stores it.
func stamp(at time.Time) sql.NullString {
	return sql.NullString{String: database.Stamp(at), Valid: true}
}

// names is a list of IDs as the statements that take a list read it: a JSON
// array, which each engine unpacks with its own function. A list of any length
// is one argument.
func names(list []string) (string, error) {
	if list == nil {
		list = []string{}
	}
	array, err := json.Marshal(list)
	return string(array), err
}
