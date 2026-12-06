package database

import (
	"context"
	"database/sql"
	"embed"
	"io/fs"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// migrations holds one history for both engines: migrations/<engine>/NNNNN_name.sql.
// Every version has a file for each engine, and TestEnginesShareOneSchema
// checks that the two engines end up with the same schema.
//
//go:embed migrations
var migrations embed.FS

// migrationLockID is the Postgres advisory lock that lets one replica migrate
// at a time.
const migrationLockID = int64(73310202601)

// migrate brings db up to the newest migration for engine.
func migrate(ctx context.Context, db *sql.DB, engine Engine) error {
	dir, dialect := "migrations/sqlite", goose.DialectSQLite3
	options := []goose.ProviderOption{goose.WithDisableGlobalRegistry(true)}
	if engine == Postgres {
		dir, dialect = "migrations/postgres", goose.DialectPostgres
		// Try the lock each second, as long as postgresMigrationTimeout allows.
		locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(migrationLockID), lock.WithLockTimeout(1, 30))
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
	_, err = provider.Up(ctx)
	return err
}
