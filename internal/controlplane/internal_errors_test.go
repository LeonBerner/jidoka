package controlplane

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// When the control plane fails on its own side, the caller reads only that it
// failed. What went wrong goes to the control plane's log.
func TestAFailureOnTheControlPlanesSideIsLoggedNotAnswered(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	db := databasetest.Open(t)
	runs := runstore.New(db)
	jobs := jobstore.New(db, runs)
	runners := fleet.New(db, runs)
	stores := Stores{Workflows: databasetest.SQLitePath(t), Jobs: jobs, Runs: runs, Leases: database.NewLeases(db), Identity: identity.New(db, runners), Fleet: runners, Factory: factory.NewStore(db, jobs)}
	log := &syncBuffer{}
	server, err := New(testConfig(), stores, testFactory(), "v1", log)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler())
	t.Cleanup(web.Close)
	f := &fixture{server: server, http: web}
	operator, err := stores.Identity.CreateToken(t.Context(), "alice", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.Pool().ExecContext(t.Context(), `ALTER TABLE jobs RENAME TO jobs_moved`); err != nil {
		t.Fatal(err)
	}
	response, body := f.call(t, http.MethodPost, jobProcedure("ListJobs"), operator, map[string]any{})
	if response.StatusCode != http.StatusInternalServerError || strings.Contains(string(body), "jobs") || !strings.Contains(string(body), `"internal error"`) {
		t.Fatalf("a failed call answered %d: %s", response.StatusCode, body)
	}
	if !strings.Contains(log.String(), "ListJobs") || !strings.Contains(log.String(), "jobs") {
		t.Fatalf("log = %q, want the store's error", log.String())
	}

	// A failure to check the caller's token is no different.
	if _, err := db.Pool().ExecContext(t.Context(), `ALTER TABLE tokens RENAME TO tokens_moved`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{jobProcedure("ListJobs"), "/mcp"} {
		response, body = f.call(t, http.MethodPost, path, operator, map[string]any{})
		if response.StatusCode != http.StatusInternalServerError || strings.Contains(string(body), "tokens") || !strings.Contains(string(body), "internal error") {
			t.Fatalf("%s: a failed token check answered %d: %s", path, response.StatusCode, body)
		}
	}
	if !strings.Contains(log.String(), "tokens") {
		t.Fatalf("log = %q, want the token check's error", log.String())
	}
}
