package tickets

import (
	"path/filepath"
	"testing"
)

func TestDeleteToken(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "tickets.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := t.Context()

	// DeleteToken removes the token completely so it cannot authenticate and does not appear in ListTokens.
	raw, err := store.CreateToken(ctx, "reload-temp", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteToken(ctx, "reload-temp"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(ctx, raw); err == nil {
		t.Fatal("deleted token still authenticates")
	}
	listed, err := store.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("ListTokens = %+v, want empty", listed)
	}
}
