package jobstore

import (
	"errors"
	"strings"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/jackc/pgx/v5/pgconn"
)

// isScheduleActiveUniqueViolation reports whether err is a unique constraint
// failure on one_active_job_per_schedule (PostgreSQL) or jobs.source
// (SQLite).
func isScheduleActiveUniqueViolation(err error) bool {
	if !database.IsUniqueViolation(err) {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" && pgErr.ConstraintName == "one_active_job_per_schedule"
	}
	msg := err.Error()
	return strings.Contains(msg, "one_active_job_per_schedule") ||
		strings.Contains(msg, "jobs.source")
}

// isSourceKeyUniqueViolation reports whether err is a unique constraint
// failure on job_entries.source_key on SQLite or PostgreSQL.
func isSourceKeyUniqueViolation(err error) bool {
	if !database.IsUniqueViolation(err) {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" && (pgErr.ConstraintName == "job_entries_source_key_key" || pgErr.TableName == "job_entries")
	}
	msg := err.Error()
	return strings.Contains(msg, "job_entries.source_key") ||
		strings.Contains(msg, "job_entries_source_key_key")
}
