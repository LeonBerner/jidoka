package tickets

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	// DatabaseMaxOpenConnsEnv overrides the default PostgreSQL connection pool size.
	DatabaseMaxOpenConnsEnv = "DATABASE_MAX_OPEN_CONNS"

	defaultPostgresMaxOpenConns    = 8
	defaultPostgresMaxIdleConns    = 2
	minPostgresMaxOpenConns        = 1
	maxPostgresMaxOpenConns        = 100
	defaultPostgresConnMaxIdleTime = 5 * time.Minute
	defaultPostgresConnMaxLifetime = 30 * time.Minute
	postgresPingTimeout            = 10 * time.Second
	postgresMigrationTimeout       = 30 * time.Second
)

func postgresMaxOpenConns() (int, error) {
	raw := strings.TrimSpace(os.Getenv(DatabaseMaxOpenConnsEnv))
	if raw == "" {
		return defaultPostgresMaxOpenConns, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < minPostgresMaxOpenConns || n > maxPostgresMaxOpenConns {
		return 0, fmt.Errorf("%s must be an integer between %d and %d (got %q)", DatabaseMaxOpenConnsEnv, minPostgresMaxOpenConns, maxPostgresMaxOpenConns, raw)
	}
	return n, nil
}

func openPostgres(dsn string) (*Store, error) {
	redacted := config.RedactDatabaseURL(dsn)
	maxOpen, err := postgresMaxOpenConns()
	if err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(strings.TrimSpace(dsn))
	if err != nil {
		return nil, fmt.Errorf("parse postgres database URL (%s): %w", redacted, sanitizeDSNError(err, dsn, redacted))
	}
	// QueryExecModeExec uses unnamed extended-protocol statements, avoiding
	// prepared-statement collisions behind PgBouncer/Neon transaction poolers
	// while preserving typed/binary BYTEA binding.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec

	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(maxOpen)
	maxIdle := min(defaultPostgresMaxIdleConns, maxOpen)
	db.SetMaxIdleConns(maxIdle)
	db.SetConnMaxIdleTime(defaultPostgresConnMaxIdleTime)
	db.SetConnMaxLifetime(defaultPostgresConnMaxLifetime)

	pingCtx, cancelPing := context.WithTimeout(context.Background(), postgresPingTimeout)
	defer cancelPing()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to postgres database (%s): %w", redacted, sanitizeDSNError(err, dsn, redacted))
	}

	migrateCtx, cancelMigrate := context.WithTimeout(context.Background(), postgresMigrationTimeout)
	defer cancelMigrate()
	if err := migrate(migrateCtx, db, dialectPostgres); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate postgres database (%s): %w", redacted, sanitizeDSNError(err, dsn, redacted))
	}
	return &Store{db: db, dialect: dialectPostgres, now: time.Now}, nil
}

func sanitizeDSNError(err error, rawDSN, redacted string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	trimmed := strings.TrimSpace(rawDSN)
	if trimmed != "" && strings.Contains(msg, trimmed) {
		return fmt.Errorf("%s", strings.ReplaceAll(msg, trimmed, redacted))
	}
	return err
}
