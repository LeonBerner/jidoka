package jobstore

import (
	"errors"
	"strings"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/jackc/pgx/v5/pgconn"
)

// PostgreSQL names the index that a write violates, and SQLite the columns.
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

func isIssueActiveUniqueViolation(err error) bool {
	if !database.IsUniqueViolation(err) {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" && pgErr.ConstraintName == "one_active_job_per_issue"
	}
	msg := err.Error()
	return strings.Contains(msg, "one_active_job_per_issue") ||
		strings.Contains(msg, "jobs.repo, jobs.issue_number")
}
