package jobstore

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// postgresdb aliases sqlitedb's types, so one interface fits both engines.
type (
	queries = sqlitedb.Querier
	conn    = sqlitedb.DBTX
	jobRow  = sqlitedb.Job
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

func stamp(at time.Time) sql.NullString { return some(database.Stamp(at)) }

func nullStamp(at *time.Time) sql.NullString {
	if at == nil {
		return sql.NullString{}
	}
	return some(database.Stamp(*at))
}

func names(list []string) string {
	if list == nil {
		list = []string{}
	}
	array, _ := json.Marshal(list) // A list of strings always marshals.
	return string(array)
}
