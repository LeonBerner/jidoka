package database

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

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
