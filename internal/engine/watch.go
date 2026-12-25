package engine

import (
	"encoding/json"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A JSON-encoded ship.Watch with an empty or absent hold means Jidoka will
// merge once checks pass, rather than hold the pull request for a person.
func WaitsForChecks(job jobstore.Job) bool {
	if job.State != jobs.PRReady {
		return false
	}
	raw := strings.TrimSpace(job.Shipping)
	if raw == "" || raw[0] != '{' {
		return false
	}
	var watch struct {
		Hold string `json:"hold"`
	}
	if err := json.Unmarshal([]byte(raw), &watch); err != nil {
		return false
	}
	return watch.Hold == ""
}
