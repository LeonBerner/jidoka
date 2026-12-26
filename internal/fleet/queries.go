package fleet

import (
	"database/sql"
	"time"

	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/fleet/internal/postgresdb"
	"github.com/LeonBerner/tsune/internal/fleet/internal/sqlitedb"
)

type (
	queries = sqlitedb.Querier
	conn    = sqlitedb.DBTX
)

func bind(engine database.Engine) func(conn) queries {
	if engine == database.Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}

func parseStamp(value string) *time.Time {
	return database.ParseTime(sql.NullString{String: value, Valid: true})
}
