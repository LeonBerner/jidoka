package controlplane

import (
	"net/http"
	"testing"

	"github.com/LeonBerner/jidoka/internal/identity"
)

// A person whose role Jidoka does not know can do nothing, not everything.
func TestAnUnknownRoleGrantsNoAccess(t *testing.T) {
	for _, scope := range []string{identity.ScopeRead, identity.ScopeRun, identity.ScopeAll} {
		if status, err := authorize(Principal{Kind: "user", Role: "owner"}, scope); err == nil || status != http.StatusForbidden {
			t.Fatalf("scope %q: status = %d, err = %v", scope, status, err)
		}
	}
}
