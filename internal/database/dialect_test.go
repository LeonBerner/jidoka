package database

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestEngineRebind(t *testing.T) {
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
			if got := SQLite.Rebind(tc.in); got != tc.in {
				t.Fatalf("sqlite rebind mutated query: %q", got)
			}
			if got := Postgres.Rebind(tc.in); got != tc.want {
				t.Fatalf("postgres rebind =\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
	if got := (&DB{engine: SQLite}).ForUpdate(); got != "" {
		t.Fatalf("sqlite ForUpdate = %q, want empty", got)
	}
	if got := (&DB{engine: Postgres}).ForUpdate(); got != " FOR UPDATE" {
		t.Fatalf("postgres ForUpdate = %q, want FOR UPDATE", got)
	}
}

func TestIsUniqueViolation(t *testing.T) {
	if !IsUniqueViolation(errors.New("constraint failed: UNIQUE constraint failed: tokens.name")) {
		t.Fatal("expected sqlite unique violation match")
	}
	if !IsUniqueViolation(errors.New("ERROR: duplicate key value violates unique constraint (SQLSTATE 23505)")) {
		t.Fatal("expected postgres unique violation match")
	}
	if IsUniqueViolation(nil) || IsUniqueViolation(errors.New("other error")) {
		t.Fatal("unexpected unique violation match")
	}
}

func TestStampsSortAndParseBack(t *testing.T) {
	earlier := time.Date(2026, 12, 6, 9, 0, 0, 5, time.UTC)
	later := earlier.Add(time.Nanosecond)
	if Stamp(earlier) >= Stamp(later) {
		t.Fatalf("stamps do not sort as times: %q, %q", Stamp(earlier), Stamp(later))
	}
	parsed := ParseTime(sql.NullString{String: Stamp(later), Valid: true})
	if parsed == nil || !parsed.Equal(later) {
		t.Fatalf("ParseTime(Stamp(%v)) = %v", later, parsed)
	}
	if ParseTime(sql.NullString{}) != nil || ParseTime(sql.NullString{String: "yesterday", Valid: true}) != nil {
		t.Fatal("ParseTime read a NULL or garbage value")
	}
}
