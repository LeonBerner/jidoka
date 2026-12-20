package runstore

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// postgresdb aliases sqlitedb's types, so one interface fits both engines.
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

func stamp(at time.Time) sql.NullString {
	return sql.NullString{String: database.Stamp(at), Valid: true}
}

func names(list []string) (string, error) {
	if list == nil {
		list = []string{}
	}
	array, err := json.Marshal(list)
	return string(array), err
}
