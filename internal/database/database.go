// Package database opens the one database every module shares and migrates it.
// It owns the leader leases and no table of any module: modules own their
// tables and query them through a DB.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	_ "modernc.org/sqlite"
)

// DB is the database, SQLite or PostgreSQL, with the schema migrated. The
// caller that opened it closes it.
type DB struct {
	sql    *sql.DB
	engine Engine
}

// Open connects to a PostgreSQL URL or a SQLite file path and migrates the
// schema to the newest version.
func Open(path string) (*DB, error) {
	if config.IsPostgresURL(path) {
		return openPostgres(path)
	}
	return openSQLite(path)
}

func openSQLite(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// The pragmas go in the DSN so that each connection sets them before any
	// transaction: SQLite ignores foreign_keys inside one.
	//
	// _txlock=immediate takes the write lock when a transaction begins. A
	// deferred transaction that reads and then writes cannot wait for the lock
	// when another process wrote in between: SQLite returns SQLITE_BUSY at
	// once, without busy_timeout. Jidoka's CLI commands write to the same file
	// as a running control plane, so they would fail at random.
	db, err := sql.Open("sqlite", path+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(0)
	db.SetConnMaxLifetime(0)
	if err = migrate(context.Background(), db, SQLite); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate sqlite database: %w", err)
	}
	if err = os.Chmod(path, 0o600); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{sql: db, engine: SQLite}, nil
}

// Close closes the connection pool.
func (d *DB) Close() error { return d.sql.Close() }

// Engine says which database d talks to.
func (d *DB) Engine() Engine { return d.engine }

// Q runs queries on the pool, written with '?' placeholders.
func (d *DB) Q() Querier { return rebinding{on: d.sql, engine: d.engine} }

// Pool is the connection pool itself, for generated queries that already carry
// the placeholders of d's engine. Nothing rebinds them.
func (d *DB) Pool() *sql.DB { return d.sql }

// ForUpdate is the suffix that locks the rows a SELECT reads until the
// transaction ends. SQLite locks the whole database, so it is empty there.
func (d *DB) ForUpdate() string {
	if d.engine == Postgres {
		return " FOR UPDATE"
	}
	return ""
}

// InTxNative runs work in a transaction and commits it unless work returns an
// error. work gets the transaction itself, whose placeholders nothing rebinds,
// for generated queries, and a Querier on the same transaction for the
// hand-written SQL of a module that has not moved to generated queries.
func (d *DB) InTxNative(ctx context.Context, work func(*sql.Tx, Querier) error) error {
	return d.inTx(ctx, nil, work)
}

// InTxReadOnly is InTxNative for a transaction that sees one snapshot of the
// database and cannot write. SQLite already gives each transaction a snapshot.
func (d *DB) InTxReadOnly(ctx context.Context, work func(*sql.Tx, Querier) error) error {
	var options *sql.TxOptions
	if d.engine == Postgres {
		options = &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	}
	return d.inTx(ctx, options, work)
}

func (d *DB) inTx(ctx context.Context, options *sql.TxOptions, work func(*sql.Tx, Querier) error) error {
	tx, err := d.sql.BeginTx(ctx, options)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx, rebinding{on: tx, engine: d.engine}); err != nil {
		return err
	}
	return tx.Commit()
}

// Stamp is how every module stores a time. It has a fixed width, so stored
// times compare correctly as text.
func Stamp(value time.Time) string { return value.UTC().Format("2006-01-02T15:04:05.000000000Z") }

// ParseTime reads a time stored by Stamp. It returns nil for NULL or a value it
// cannot read.
func ParseTime(value sql.NullString) *time.Time {
	if !value.Valid {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	if err != nil {
		return nil
	}
	return &parsed
}
