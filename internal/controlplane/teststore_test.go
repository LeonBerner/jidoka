package controlplane

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

// openTestStore opens a fresh SQLite store by default, or an isolated
// per-test PostgreSQL schema when TEST_POSTGRES_URL is set.
func openTestStore(t *testing.T) *tickets.Store {
	t.Helper()
	return tickets.New(databasetest.Open(t))
}
