package database

import (
	"github.com/LeonBerner/jidoka/internal/database/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/database/internal/sqlitedb"
)

type (
	queries = sqlitedb.Querier
	conn    = sqlitedb.DBTX
)

func bind(engine Engine) func(conn) queries {
	if engine == Postgres {
		return func(c conn) queries { return postgresdb.New(c) }
	}
	return func(c conn) queries { return sqlitedb.New(c) }
}
