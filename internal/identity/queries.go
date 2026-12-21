package identity

import (
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/postgresdb"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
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

type transaction struct {
	queries
	raw *sql.Tx
}

func found(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func orNull(value string) sql.NullString { return sql.NullString{String: value, Valid: value != ""} }

func parseStamp(value string) time.Time {
	return *database.ParseTime(sql.NullString{String: value, Valid: true})
}
