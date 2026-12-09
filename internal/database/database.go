// Package database opens the one database every module shares and migrates it.
// It owns the leader leases and no table of any module: modules own their
// tables and run their generated queries on a DB's pool or on a transaction
// it hands out.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "modernc.org/sqlite"
)

// Engine is the database a DB talks to.
type Engine int

const (
	SQLite Engine = iota
	Postgres
)

// DB is the database, SQLite or PostgreSQL, with the schema migrated. The
// caller that opened it closes it.
type DB struct {
	sql    *sql.DB
	engine Engine
	// postgres is how to open a connection of its own to PostgreSQL, which a
	// Channel listens on. It is nil on SQLite.
	postgres *pgx.ConnConfig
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
	if err := restrictSQLiteFiles(path); err != nil {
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
	return &DB{sql: db, engine: SQLite}, nil
}

// restrictSQLiteFiles makes the database at path, and the -wal and -shm files
// beside it, readable and writable only by their owner, since they hold tokens
// and every job. SQLite gives a -wal or -shm file it makes the database's mode,
// so the database is made before SQLite opens it.
func restrictSQLiteFiles(path string) error {
	file, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	file.Close()
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(name, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Close closes the connection pool.
func (d *DB) Close() error { return d.sql.Close() }

// Engine says which database d talks to.
func (d *DB) Engine() Engine { return d.engine }

// Pool is the connection pool itself, which the generated queries of each
// module run on. They carry the placeholders of d's engine, and nothing
// rewrites them on the way to the driver.
func (d *DB) Pool() *sql.DB { return d.sql }

// InTx runs work in a transaction and commits it unless work returns an error.
// work gets the transaction itself, which generated queries run on.
func (d *DB) InTx(ctx context.Context, work func(*sql.Tx) error) error {
	return d.inTx(ctx, nil, work)
}

// InTxReadOnly is InTx for a transaction that sees one snapshot of the
// database and cannot write. SQLite already gives each transaction a snapshot.
func (d *DB) InTxReadOnly(ctx context.Context, work func(*sql.Tx) error) error {
	var options *sql.TxOptions
	if d.engine == Postgres {
		options = &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	}
	return d.inTx(ctx, options, work)
}

func (d *DB) inTx(ctx context.Context, options *sql.TxOptions, work func(*sql.Tx) error) error {
	tx, err := d.sql.BeginTx(ctx, options)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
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
