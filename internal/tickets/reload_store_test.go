package tickets

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

func TestDeleteToken(t *testing.T) {
	store := New(databasetest.OpenSQLite(t))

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
