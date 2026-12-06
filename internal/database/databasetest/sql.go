package databasetest

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/database"
)

// Querier runs a statement that a test writes with a '?' for each parameter,
// whichever engine the database is.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SQL returns a Querier on db's pool, for the statements a test uses to set up
// or check a table directly. On PostgreSQL it rewrites each '?' to $1, $2, and
// so on, so a statement may not hold a '?' that is not a parameter. Production
// code runs only the statements sqlc generated for each engine, so it never
// does this.
func SQL(db *database.DB) Querier {
	return querier{pool: db.Pool(), postgres: db.Engine() == database.Postgres}
}

type querier struct {
	pool     *sql.DB
	postgres bool
}

func (q querier) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return q.pool.ExecContext(ctx, q.rewrite(query), args...)
}

func (q querier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return q.pool.QueryContext(ctx, q.rewrite(query), args...)
}

func (q querier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return q.pool.QueryRowContext(ctx, q.rewrite(query), args...)
}

func (q querier) rewrite(query string) string {
	if !q.postgres {
		return query
	}
	var rewritten strings.Builder
	parameters := 0
	for _, character := range query {
		if character != '?' {
			rewritten.WriteRune(character)
			continue
		}
		parameters++
		rewritten.WriteString("$" + strconv.Itoa(parameters))
	}
	return rewritten.String()
}
