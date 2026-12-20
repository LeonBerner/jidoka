package database

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	DatabaseMaxOpenConnsEnv = "DATABASE_MAX_OPEN_CONNS"

	defaultPostgresMaxOpenConns    = 8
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

func openPostgres(dsn string) (*DB, error) {
	redacted := config.RedactDatabaseURL(dsn)
	maxOpen, err := postgresMaxOpenConns()
	if err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(strings.TrimSpace(dsn))
	if err != nil {
		return nil, fmt.Errorf("parse postgres database URL (%s): %w", redacted, sanitizeDSNError(err, dsn, redacted))
	}
	if err := requireVerifiedTLS(cfg); err != nil {
		return nil, fmt.Errorf("postgres database URL (%s): %w", redacted, err)
	}
	// QueryExecModeExec uses unnamed extended-protocol statements, avoiding
	// prepared-statement collisions behind PgBouncer/Neon transaction poolers
	// while preserving typed BYTEA binding.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec

	db := stdlib.OpenDB(*cfg)
	// The pool keeps every connection it may open, so a burst of work reuses the
	// connections the last one opened, instead of paying a backend process and
	// a SCRAM handshake for each. ConnMaxIdleTime still closes them once the
	// process has been quiet for a while.
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxOpen)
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
	if err := migrate(migrateCtx, db, Postgres); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate postgres database (%s): %w", redacted, sanitizeDSNError(err, dsn, redacted))
	}
	return &DB{sql: db, engine: Postgres, postgres: cfg}, nil
}

// requireVerifiedTLS refuses a connection to a host on the network unless TLS
// checks the server's certificate, as sslmode=verify-full or verify-ca do. A
// Unix socket or a loopback address never leaves the machine, so it may go
// without. Every host is checked, including the fallbacks pgx tries next, which
// is how sslmode=prefer and allow fall back to no TLS.
func requireVerifiedTLS(cfg *pgx.ConnConfig) error {
	targets := []*pgconn.FallbackConfig{{Host: cfg.Host, TLSConfig: cfg.TLSConfig}}
	targets = append(targets, cfg.Fallbacks...)
	for _, target := range targets {
		if isLocalPostgresHost(target.Host) {
			continue
		}
		tlsConfig := target.TLSConfig
		if tlsConfig == nil || (tlsConfig.InsecureSkipVerify && tlsConfig.VerifyPeerCertificate == nil) {
			return fmt.Errorf("host %s is reached without checking its certificate; use sslmode=verify-full (or verify-ca with sslrootcert), or connect over a Unix socket or loopback", target.Host)
		}
	}
	return nil
}

func isLocalPostgresHost(host string) bool {
	if strings.HasPrefix(host, "/") || host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
