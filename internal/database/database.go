// Package database opens the one database every module shares and migrates it.
// It owns the leader leases and the ID of the server, which belongs to the data,
// and no table of any module. Modules own their tables and run their generated
// queries on a DB's pool or on a transaction that it hands out.
package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "modernc.org/sqlite"
)

type Engine int

const (
	SQLite Engine = iota
	Postgres
)

type DB struct {
	sql      *sql.DB
	engine   Engine
	postgres *pgx.ConnConfig
	made     bool
}

func Open(path string) (*DB, error) {
	if dsn.IsPostgres(path) {
		return openPostgres(path)
	}
	return openSQLite(path)
}

func openSQLite(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	made, err := restrictSQLiteFiles(path)
	if err != nil {
		return nil, err
	}
	// The pragmas go in the DSN, since SQLite ignores foreign_keys inside a
	// transaction.
	// _txlock=immediate takes the write lock when a transaction begins. Without it,
	// a transaction that reads and then writes gets SQLITE_BUSY at once when another
	// process wrote in between. The CLI writes to the same file as a running control
	// plane.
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
	return &DB{sql: db, engine: SQLite, made: made}, nil
}

// SQLite gives a -wal or -shm file the mode of the database, so the database is
// made before SQLite opens it.
func restrictSQLiteFiles(path string) (made bool, err error) {
	file, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return false, err
	}
	info, err := file.Stat()
	file.Close()
	if err != nil {
		return false, err
	}
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(name, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return info.Size() == 0, nil
}

func (d *DB) Close() error { return d.sql.Close() }

func (d *DB) Engine() Engine { return d.engine }

// Made reports whether Open made this database. It is false for each PostgreSQL database, which a person makes.
func (d *DB) Made() bool { return d.made }

// A statement must use the placeholders of d's engine.
func (d *DB) Pool() *sql.DB { return d.sql }

func (d *DB) InTx(ctx context.Context, work func(*sql.Tx) error) error {
	return d.inTx(ctx, nil, work)
}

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

// The width is fixed, so stored times compare correctly as text.
func Stamp(value time.Time) string { return value.UTC().Format("2006-01-02T15:04:05.000000000Z") }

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

// RandomHex returns the random part of a row's ID.
func RandomHex(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}
