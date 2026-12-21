package database

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Every version has a file for each engine. TestEnginesShareOneSchema checks
// that both engines get the same schema.
//
//go:embed migrations
var migrations embed.FS

const migrationLockID = int64(73310202601)

func migrate(ctx context.Context, db *sql.DB, engine Engine) error {
	dir, dialect := "migrations/sqlite", goose.DialectSQLite3
	options := []goose.ProviderOption{goose.WithDisableGlobalRegistry(true)}
	if engine == Postgres {
		dir, dialect = "migrations/postgres", goose.DialectPostgres
		locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(migrationLockID), lock.WithLockTimeout(1, uint64(postgresMigrationTimeout/time.Second)))
		if err != nil {
			return err
		}
		options = append(options, goose.WithSessionLocker(locker))
	}
	files, err := fs.Sub(migrations, dir)
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(dialect, db, files, options...)
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return err
	}
	// A newer Jidoka made a database ahead of this build, and Jidoka never migrates
	// down (ADR 0004).
	current, target, err := provider.GetVersions(ctx)
	if err != nil {
		return err
	}
	if current > target {
		return fmt.Errorf("the database is at schema version %d, past this build's %d: a newer Jidoka made it, so run that Jidoka or a newer one (ADR 0004)", current, target)
	}
	return nil
}
