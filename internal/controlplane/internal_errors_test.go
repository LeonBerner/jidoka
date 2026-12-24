package controlplane_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func TestAFailureOnTheControlPlanesSideIsLoggedNotAnswered(t *testing.T) {
	const list = "/api/jidoka.v1.JobService/ListJobs"
	p := planetest.Start(t, planetest.Options{}).Beside(t, planetest.Options{})
	breaks := func(table string) {
		t.Helper()
		if _, err := p.Stores.Database.Pool().ExecContext(t.Context(), `ALTER TABLE `+table+` RENAME TO `+table+`_moved`); err != nil {
			t.Fatal(err)
		}
	}

	breaks("jobs")
	if answer := p.Operator.Post(t, list, map[string]any{}); answer.Status != http.StatusInternalServerError || strings.Contains(answer.Body, "jobs") || !strings.Contains(answer.Body, `"internal error"`) {
		t.Fatalf("a failed call answered %d: %s", answer.Status, answer.Body)
	}
	if !strings.Contains(p.Log.String(), "ListJobs") || !strings.Contains(p.Log.String(), "jobs") {
		t.Fatalf("log = %s, want the store's error", p.Log)
	}

	p.Log.Forget()
	breaks("tokens")
	for _, path := range []string{list, "/mcp"} {
		if answer := p.Operator.Post(t, path, map[string]any{}); answer.Status != http.StatusInternalServerError || strings.Contains(answer.Body, "tokens") || !strings.Contains(answer.Body, "internal error") {
			t.Fatalf("%s: a failed token check answered %d: %s", path, answer.Status, answer.Body)
		}
	}
	if !strings.Contains(p.Log.String(), "tokens") {
		t.Fatalf("log = %s, want the token check's error", p.Log)
	}
}
