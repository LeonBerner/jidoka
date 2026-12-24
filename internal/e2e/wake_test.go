package e2e

import (
	"net/url"
	"testing"

	"github.com/dbos-inc/dbos-transact-golang/dbos"

	"github.com/LeonBerner/jidoka/internal/config"
)

func (s *system) wake(t *testing.T, jobID string) {
	t.Helper()
	address := s.database
	if !config.IsPostgresURL(address) {
		address = (&url.URL{Scheme: "sqlite", Path: address}).String()
	}
	client, err := dbos.NewContext(t.Context(), dbos.Config{AppName: "jidoka", ApplicationVersion: "1", DatabaseURL: address})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbos.Shutdown(client, 0) })
	workflows, err := dbos.ListWorkflows(client, dbos.WithFilterDeduplicationID(jobID))
	if err != nil || len(workflows) != 1 {
		t.Fatalf("workflows of job %s = %+v, err = %v; want one", jobID, workflows, err)
	}
	if err := dbos.Send(client, workflows[0].ID, "", "wake"); err != nil {
		t.Fatal(err)
	}
}
