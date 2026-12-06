package tickets

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestDialectRebind(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "basic placeholders",
			in:   "SELECT * FROM tickets WHERE id=? AND state=?",
			want: "SELECT * FROM tickets WHERE id=$1 AND state=$2",
		},
		{
			name: "preserves question mark inside single quotes and escaped quotes",
			in:   "SELECT 'don''t?' FROM t WHERE a=? AND b='a?b' AND c=?",
			want: "SELECT 'don''t?' FROM t WHERE a=$1 AND b='a?b' AND c=$2",
		},
		{
			name: "preserves question marks in line and block comments",
			in:   "SELECT ? -- why?\n/* what? */ FROM t WHERE x=?",
			want: "SELECT $1 -- why?\n/* what? */ FROM t WHERE x=$2",
		},
		{
			name: "no placeholders unchanged",
			in:   "SELECT 1",
			want: "SELECT 1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dialectSQLite.rebind(tc.in); got != tc.in {
				t.Fatalf("sqlite rebind mutated query: %q", got)
			}
			if got := dialectPostgres.rebind(tc.in); got != tc.want {
				t.Fatalf("postgres rebind =\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
	if dialectSQLite.forUpdate() != "" {
		t.Fatalf("sqlite forUpdate = %q, want empty", dialectSQLite.forUpdate())
	}
	if dialectPostgres.forUpdate() != " FOR UPDATE" {
		t.Fatalf("postgres forUpdate = %q, want FOR UPDATE", dialectPostgres.forUpdate())
	}
	if boolToInt(false) != 0 || boolToInt(true) != 1 {
		t.Fatalf("boolToInt unexpected results")
	}
	if !isUniqueViolation(errors.New("constraint failed: UNIQUE constraint failed: tokens.name")) {
		t.Fatal("expected sqlite unique violation match")
	}
	if !isUniqueViolation(errors.New("ERROR: duplicate key value violates unique constraint (SQLSTATE 23505)")) {
		t.Fatal("expected postgres unique violation match")
	}
	if isUniqueViolation(nil) || isUniqueViolation(errors.New("other error")) {
		t.Fatal("unexpected unique violation match")
	}

	sqliteScheduleErr := errors.New("constraint failed: UNIQUE constraint failed: tickets.source (2067)")
	sqliteSourceKeyErr := errors.New("constraint failed: UNIQUE constraint failed: ticket_entries.source_key (2067)")
	pgScheduleErr := fmt.Errorf("update ticket: %w", &pgconn.PgError{
		Code:           "23505",
		TableName:      "tickets",
		ConstraintName: "one_active_ticket_per_schedule",
	})
	pgSourceKeyErr := fmt.Errorf("insert entry: %w", &pgconn.PgError{
		Code:           "23505",
		TableName:      "ticket_entries",
		ConstraintName: "ticket_entries_source_key_key",
	})
	pgOtherErr := &pgconn.PgError{
		Code:           "23505",
		TableName:      "tokens",
		ConstraintName: "one_active_token_per_name",
	}

	for _, err := range []error{
		sqliteScheduleErr,
		pgScheduleErr,
		errors.New(`ERROR: duplicate key value violates unique constraint "one_active_ticket_per_schedule" (SQLSTATE 23505)`),
	} {
		if !isScheduleActiveUniqueViolation(err) {
			t.Fatalf("expected schedule unique violation match for %v", err)
		}
		if isSourceKeyUniqueViolation(err) {
			t.Fatalf("schedule unique violation misclassified as source_key: %v", err)
		}
	}
	for _, err := range []error{
		sqliteSourceKeyErr,
		pgSourceKeyErr,
		errors.New(`ERROR: duplicate key value violates unique constraint "ticket_entries_source_key_key" (SQLSTATE 23505)`),
	} {
		if !isSourceKeyUniqueViolation(err) {
			t.Fatalf("expected source_key unique violation match for %v", err)
		}
		if isScheduleActiveUniqueViolation(err) {
			t.Fatalf("source_key unique violation misclassified as schedule: %v", err)
		}
	}
	for _, err := range []error{nil, errors.New("other error"), pgOtherErr} {
		if isScheduleActiveUniqueViolation(err) || isSourceKeyUniqueViolation(err) {
			t.Fatalf("unexpected constraint match for %v", err)
		}
	}
}
