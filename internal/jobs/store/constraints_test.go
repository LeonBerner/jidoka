package jobstore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConstraintViolationsAreTold(t *testing.T) {
	sqliteScheduleErr := errors.New("constraint failed: UNIQUE constraint failed: jobs.source (2067)")
	sqliteSourceKeyErr := errors.New("constraint failed: UNIQUE constraint failed: job_entries.source_key (2067)")
	pgScheduleErr := fmt.Errorf("update job: %w", &pgconn.PgError{
		Code:           "23505",
		TableName:      "jobs",
		ConstraintName: "one_active_job_per_schedule",
	})
	pgSourceKeyErr := fmt.Errorf("insert entry: %w", &pgconn.PgError{
		Code:           "23505",
		TableName:      "job_entries",
		ConstraintName: "job_entries_source_key_key",
	})
	pgOtherErr := &pgconn.PgError{
		Code:           "23505",
		TableName:      "tokens",
		ConstraintName: "one_active_token_per_name",
	}

	for _, err := range []error{
		sqliteScheduleErr,
		pgScheduleErr,
		errors.New(`ERROR: duplicate key value violates unique constraint "one_active_job_per_schedule" (SQLSTATE 23505)`),
	} {
		if !isScheduleActiveUniqueViolation(err) {
			t.Fatalf("expected schedule unique violation match for %v", err)
		}
	}
	for _, err := range []error{nil, errors.New("other error"), pgOtherErr, sqliteSourceKeyErr, pgSourceKeyErr} {
		if isScheduleActiveUniqueViolation(err) {
			t.Fatalf("unexpected constraint match for %v", err)
		}
	}
}

func TestIssueConstraintViolationIsTold(t *testing.T) {
	for _, err := range []error{
		errors.New("constraint failed: UNIQUE constraint failed: jobs.repo, jobs.issue_number (2067)"),
		fmt.Errorf("update job: %w", &pgconn.PgError{Code: "23505", TableName: "jobs", ConstraintName: "one_active_job_per_issue"}),
	} {
		if !isIssueActiveUniqueViolation(err) {
			t.Fatalf("expected issue unique violation match for %v", err)
		}
	}
	for _, err := range []error{
		nil,
		errors.New("other error"),
		errors.New("constraint failed: UNIQUE constraint failed: jobs.source (2067)"),
		errors.New("constraint failed: UNIQUE constraint failed: job_entries.source_key (2067)"),
		&pgconn.PgError{Code: "23505", TableName: "jobs", ConstraintName: "one_active_job_per_schedule"},
		&pgconn.PgError{Code: "23505", TableName: "job_entries", ConstraintName: "job_entries_source_key_key"},
		&pgconn.PgError{Code: "23505", TableName: "tokens", ConstraintName: "one_active_token_per_name"},
	} {
		if isIssueActiveUniqueViolation(err) {
			t.Fatalf("unexpected constraint match for %v", err)
		}
	}
}
