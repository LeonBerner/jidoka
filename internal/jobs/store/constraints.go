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

// isIssueActiveUniqueViolation reports whether err is a unique constraint
// failure on one_active_job_per_issue (PostgreSQL) or on jobs.repo and
// jobs.issue_number (SQLite).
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
