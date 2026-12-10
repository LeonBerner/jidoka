package jobstore

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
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
	// jobRow is a row of the jobs table, which every statement that reads jobs returns.
	jobRow = sqlitedb.Job
)

// bind returns the constructor of the generated queries for engine.
func bind(engine database.Engine) func(conn) queries {
	if engine == database.Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}

// some is a value for a nullable text column that has one.
func some(value string) sql.NullString { return sql.NullString{String: value, Valid: true} }

// orNull is a value for a nullable text column that is NULL when value is empty.
func orNull(value string) sql.NullString { return sql.NullString{String: value, Valid: value != ""} }

// nullInt is a value for a nullable integer column that is NULL when value is zero.
func nullInt(value int) sql.NullInt64 { return sql.NullInt64{Int64: int64(value), Valid: value != 0} }

// flag is a value for an integer column that holds a yes or no: 1 or 0.
func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// nullStamp is a time as every nullable timestamp column stores it, or NULL for nil.
func nullStamp(at *time.Time) sql.NullString {
	if at == nil {
		return sql.NullString{}
	}
	return some(database.Stamp(*at))
}

// names is a list of strings as the statements that take a list read it: a JSON
// array, which each engine unpacks with its own function. A list of any length
// is one argument.
func names(list []string) string {
	if list == nil {
		list = []string{}
	}
	array, _ := json.Marshal(list) // A list of strings always marshals.
	return string(array)
}
