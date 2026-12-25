package engine

import (
	"encoding/json"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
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
	var watch ship.Watch
	if err := json.Unmarshal([]byte(raw), &watch); err != nil {
		return false
	}
	return watch.Hold == ""
}

// HoldOf is why Jidoka left the pull request of a job to a person.
func HoldOf(job jobstore.Job, entries []jobstore.Entry) string {
	if job.State != jobs.PRReady || WaitsForChecks(job) {
		return ""
	}
	for i := len(entries) - 1; i >= 0; i-- {
		switch entries[i].Kind {
		case jobstore.EntryMessage:
			return entries[i].Body
		case jobstore.EntryReport:
			if _, summary, found := strings.Cut(entries[i].Body, ": "); found {
				return summary
			}
			return entries[i].Body
		}
	}
	return ""
}
