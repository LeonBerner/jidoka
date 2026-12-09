package database

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPostgresMaxOpenConnsValidation(t *testing.T) {
	t.Setenv(DatabaseMaxOpenConnsEnv, "")
	if n, err := postgresMaxOpenConns(); err != nil || n != defaultPostgresMaxOpenConns {
		t.Fatalf("default = (%d, %v), want (%d, nil)", n, err, defaultPostgresMaxOpenConns)
	}
	t.Setenv(DatabaseMaxOpenConnsEnv, "16")
	if n, err := postgresMaxOpenConns(); err != nil || n != 16 {
		t.Fatalf("valid = (%d, %v), want (16, nil)", n, err)
	}
	for _, bad := range []string{"0", "-5", "101", "abc"} {
		t.Setenv(DatabaseMaxOpenConnsEnv, bad)
		if _, err := postgresMaxOpenConns(); err == nil {
			t.Fatalf("expected error for %s=%q", DatabaseMaxOpenConnsEnv, bad)
		}
	}
}

func TestPostgresRefusesARemoteHostWithoutVerifiedTLS(t *testing.T) {
	for _, dsn := range []string{
		"postgres://jidoka:secret@db.example.com/jidoka",
		"postgres://jidoka:secret@db.example.com/jidoka?sslmode=disable",
		"postgres://jidoka:secret@db.example.com/jidoka?sslmode=allow",
		"postgres://jidoka:secret@db.example.com/jidoka?sslmode=prefer",
		"postgres://jidoka:secret@db.example.com/jidoka?sslmode=require",
		"postgres://jidoka:secret@10.0.0.5:5432/jidoka?sslmode=require",
		"postgres://jidoka:secret@localhost,db.example.com/jidoka?sslmode=disable",
	} {
		t.Run(dsn, func(t *testing.T) {
			_, err := Open(dsn)
			if err == nil || !strings.Contains(err.Error(), "sslmode=verify-full") {
				t.Fatalf("Open = %v, want it refused for want of verified TLS", err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error %q holds the password", err)
			}
		})
	}
}

func TestPostgresAcceptsVerifiedTLSOrALocalConnection(t *testing.T) {
	for _, dsn := range []string{
		"postgres://jidoka:secret@db.example.com/jidoka?sslmode=verify-full",
		"postgres://jidoka:secret@db.example.com/jidoka?sslmode=verify-ca",
		"postgres://jidoka:secret@db.example.com/jidoka?sslrootcert=system",
		"postgres://jidoka:secret@localhost/jidoka?sslmode=disable",
		"postgres://jidoka:secret@127.0.0.1:5432/jidoka?sslmode=disable",
		"postgres://jidoka:secret@[::1]:5432/jidoka?sslmode=prefer",
		"postgres://jidoka:secret@/jidoka?host=/cloudsql/project:region:instance",
	} {
		t.Run(dsn, func(t *testing.T) {
			cfg, err := pgx.ParseConfig(dsn)
			if err != nil {
				t.Fatal(err)
			}
			if err := requireVerifiedTLS(cfg); err != nil {
				t.Fatalf("requireVerifiedTLS = %v, want nil", err)
			}
		})
	}
}
