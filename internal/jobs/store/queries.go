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
	queries = sqlitedb.Querier
	// conn is a pool or a transaction.
	conn   = sqlitedb.DBTX
	jobRow = sqlitedb.Job
)

func bind(engine database.Engine) func(conn) queries {
	if engine == database.Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}

func some(value string) sql.NullString { return sql.NullString{String: value, Valid: true} }

func orNull(value string) sql.NullString { return sql.NullString{String: value, Valid: value != ""} }

func nullInt(value int) sql.NullInt64 { return sql.NullInt64{Int64: int64(value), Valid: value != 0} }

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func nullStamp(at *time.Time) sql.NullString {
	if at == nil {
		return sql.NullString{}
	}
	return some(database.Stamp(*at))
}

// names is a list of strings as the statements that take a list read it. It is
// a JSON array, which each engine unpacks with its own function. A list of any length
// is one argument.
func names(list []string) string {
	if list == nil {
		list = []string{}
	}
	array, _ := json.Marshal(list) // A list of strings always marshals.
	return string(array)
}
