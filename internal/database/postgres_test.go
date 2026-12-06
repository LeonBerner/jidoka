package database

import "testing"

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
