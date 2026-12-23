package controlplane

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
)

func jobProcedure(method string) string { return "/api/jidoka.v1.JobService/" + method }

func (f *fixture) connect(t *testing.T) {
	t.Helper()
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	f.server.config.GitHub.Repositories = []string{"owner/repo"}
	f.server.config.Projects = map[string]config.Project{"owner/repo": {AutoMerge: true}}
	f.server.intake.Repositories = []string{"owner/repo"}
}
