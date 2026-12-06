package database

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// Engine is the database a DB talks to.
type Engine int

const (
	SQLite Engine = iota
	Postgres
)

// Rebind converts SQLite-style '?' placeholders into PostgreSQL '$1, $2, ...'
// placeholders when e is Postgres, skipping single-quoted string literals
// (including escaped ” quotes) and SQL comments (-- and /* */).
func (e Engine) Rebind(query string) string {
	if e != Postgres || !strings.ContainsRune(query, '?') {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	param := 1
	inQuote := false
	inLineComment := false
	inBlockComment := false

	for i := 0; i < len(query); i++ {
		c := query[i]
		if inLineComment {
			out.WriteByte(c)
			if c == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			out.WriteByte(c)
			if c == '*' && i+1 < len(query) && query[i+1] == '/' {
				out.WriteByte('/')
				i++
				inBlockComment = false
			}
			continue
		}
		if inQuote {
			out.WriteByte(c)
			if c == '\'' {
				if i+1 < len(query) && query[i+1] == '\'' {
					out.WriteByte('\'')
					i++
				} else {
					inQuote = false
				}
			}
			continue
		}
		if c == '\'' {
			inQuote = true
			out.WriteByte(c)
			continue
		}
		if c == '-' && i+1 < len(query) && query[i+1] == '-' {
			inLineComment = true
			out.WriteString("--")
			i++
			continue
		}
		if c == '/' && i+1 < len(query) && query[i+1] == '*' {
			inBlockComment = true
			out.WriteString("/*")
			i++
			continue
		}
		if c == '?' {
			out.WriteByte('$')
			out.WriteString(strconv.Itoa(param))
			param++
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

// Querier runs queries written with '?' placeholders on either engine. A DB
// hands out one for its pool and one for each transaction.
type Querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// rebinding runs queries on a pool or a transaction, after Rebind.
type rebinding struct {
	on     Querier
	engine Engine
}

func (q rebinding) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return q.on.QueryContext(ctx, q.engine.Rebind(query), args...)
}

func (q rebinding) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return q.on.QueryRowContext(ctx, q.engine.Rebind(query), args...)
}

func (q rebinding) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return q.on.ExecContext(ctx, q.engine.Rebind(query), args...)
}

// IsUniqueViolation reports whether err is a unique constraint failure on
// SQLite or PostgreSQL.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLSTATE 23505") ||
		strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "constraint failed: UNIQUE")
}
